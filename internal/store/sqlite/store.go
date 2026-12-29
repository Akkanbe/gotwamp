//declscope:namespace sqlite

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// defaultHistory is the History of store.NewMemory when Config.History is
// not positive, which Open needs to know how much to load.
const defaultHistory = 1440

// batchSize bounds the results one transaction writes.
const batchSize = 256

// warnEvery bounds how often the writer warns about dropped results and
// write errors.
const warnEvery = time.Minute

// Store is the SQLite result store. It implements store.Store; its methods
// are safe for concurrent use. Close it to flush and release the database.
type Store struct {
	cfg     Config
	history int
	db      *sql.DB
	mem     *store.Memory
	ops     chan op
	done    chan struct{}

	// mu guards closed: Publish and the queued calls take it shared, so
	// that Close does not close ops under them.
	mu     sync.RWMutex
	closed bool

	written, dropped, failed atomic.Uint64

	// infoIDs maps the session descriptions written to their rows; the
	// writer owns it, and payload. Its keys are weak: a description no
	// event uses any more is collected, and its entry dropped later.
	infoIDs map[weak.Pointer[store.SessionInfo]]int64
	payload *compactPayload
	// lastID is the highest id that a result was given: none in the database
	// has a higher one. The writer owns it, and undeleted.
	lastID int64
	// undeleted are the deleted sessions whose results are still in the
	// database, because a transaction failed, with lastID at that time: the
	// results a session of that name has had since have higher ids.
	undeleted map[string]int64
	// locked is whether another process held the lock of the database when
	// it last refused to delete something: the next deletion would only
	// wait for the lock again. The writer sets it.
	locked atomic.Bool
	// infos maps rows back to shared descriptions for the readers, weakly
	// too: it shares a description while events hold it and never keeps
	// one alive. infosMu is never held while waiting for the
	// database, whose one connection the writer may hold.
	infosMu sync.Mutex
	infos   map[int64]weak.Pointer[store.SessionInfo]

	warnMu   sync.Mutex
	lastWarn map[string]time.Time
}

// op is one request to the writer, in the order of the calls.
type op struct {
	event   *store.Event  // a result to insert
	deleted string        // a session to delete
	sweep   bool          // delete expired results now
	done    chan struct{} // closed once everything before is committed
}

// Stats are the counters of a Store.
type Stats struct {
	// Written counts results committed to the database.
	Written uint64
	// Dropped counts results not written because the writer was behind by
	// Config.Buffer, or the store was closed.
	Dropped uint64
	// Failed counts results the database refused.
	Failed uint64
}

var _ store.Store = (*Store)(nil)

// Open opens the database at cfg.Path, creating it, upgrading its schema and
// deleting what the retention expired, and loads the latest results of each
// session into memory. A corrupt file is an error wrapping ErrCorrupt, or
// with cfg.ResetCorrupt is moved aside for an empty database.
func Open(cfg Config) (*Store, error) {
	if cfg.Path == "" {
		return nil, errors.New("sqlite store: no path")
	}
	cfg.withDefaults()
	s, err := newStore(cfg)
	if errors.Is(err, ErrCorrupt) && cfg.ResetCorrupt {
		aside, merr := moveAside(cfg.Path, cfg.Now())
		if merr != nil {
			return nil, errors.Join(err, merr)
		}
		cfg.Logger.Warn("sqlite store: corrupt result database moved aside; starting empty", "path", cfg.Path, "moved_to", aside, "err", err)
		s, err = newStore(cfg)
	}
	if err != nil {
		return nil, err
	}
	go s.run()
	return s, nil
}

// newStore is Open for a complete cfg, without the writer goroutine. An
// index that does not match its table passes the integrity check of openDB
// and is first noticed by the sweep or the load, so their errors may wrap
// ErrCorrupt as well.
func newStore(cfg Config) (*Store, error) {
	db, err := openDB(cfg.Path)
	if err != nil {
		return nil, err
	}
	s := &Store{
		cfg:       cfg,
		history:   cfg.History,
		db:        db,
		mem:       store.NewMemory(cfg.History, cfg.MaxPackets),
		ops:       make(chan op, cfg.Buffer),
		done:      make(chan struct{}),
		infoIDs:   make(map[weak.Pointer[store.SessionInfo]]int64),
		payload:   newCompactPayload(),
		undeleted: make(map[string]int64),
		infos:     make(map[int64]weak.Pointer[store.SessionInfo]),
		lastWarn:  make(map[string]time.Time),
	}
	if s.history <= 0 {
		s.history = defaultHistory
	}
	// Only the sweep is slower without it: not a reason to refuse to start.
	if _, err := db.Exec(resultsByInfo); err != nil {
		cfg.Logger.Warn("sqlite store: index not created", "path", cfg.Path, "err", err)
	}
	if err := s.sweep(); err != nil {
		_ = db.Close()
		return nil, corrupt(err)
	}
	if err := errors.Join(db.QueryRow(`SELECT coalesce(max(id), 0) FROM results`).Scan(&s.lastID), s.load()); err != nil {
		_ = db.Close()
		return nil, corrupt(err)
	}
	return s, nil
}

// latestQuery reads the results of a session published last, in the order they
// were published: that of their ids, whatever the clock said meanwhile. The
// unary plus has them found in an index. In the order of the table, SQLite
// would read all of it for a session with few results.
const latestQuery = `SELECT ` + columns + ` FROM results WHERE id IN (SELECT id FROM results WHERE session = ? ORDER BY +id DESC LIMIT ?) ORDER BY id`

// load fills the memory with the latest History results of each session.
func (s *Store) load() error {
	rows, err := s.db.Query(`SELECT DISTINCT session FROM results ORDER BY session`)
	if err != nil {
		return fmt.Errorf("sqlite store: load: %w", err)
	}
	var sessions []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return fmt.Errorf("sqlite store: load: %w", err)
		}
		sessions = append(sessions, name)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("sqlite store: load: %w", err)
	}
	for _, name := range sessions {
		events, err := s.query(latestQuery, name, s.history)
		if err != nil {
			return fmt.Errorf("sqlite store: load %q: %w", name, err)
		}
		for _, e := range events {
			s.mem.Publish(e)
		}
	}
	return nil
}

// Publish implements store.ResultSink: the memory and the watchers get e at
// once, and the summaries and run errors of named sessions are queued for
// the database. When the writer is Config.Buffer results behind, e is not
// written and is counted in Stats.Dropped. The Summary and Error of e must
// not be modified afterwards.
func (s *Store) Publish(e store.Event) {
	s.mem.Publish(e)
	if !kept(&e) {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		s.dropped.Add(1)
		return
	}
	select {
	case s.ops <- op{event: &e}:
	default:
		s.dropped.Add(1)
		s.warn("dropped", "sqlite store: writer behind; results not kept", "dropped", s.dropped.Load())
	}
}

// Recent implements store.Store from memory: at most Config.History results.
func (s *Store) Recent(session string, n int) []store.Event { return s.mem.Recent(session, n) }

// Packets implements store.Store from memory.
func (s *Store) Packets(session string) []store.PacketSample { return s.mem.Packets(session) }

// Sessions implements store.Store from memory, which Open fills with every
// session the database has results of.
func (s *Store) Sessions() []string { return s.mem.Sessions() }

// Watch implements store.Store.
func (s *Store) Watch(opts store.WatchOptions) *store.Watcher { return s.mem.Watch(opts) }

// Page implements store.Store. Summaries since a time come from the database,
// after the writer has caught up: they reach back as far as the retention,
// beyond History, and it reads no more of them than the page has. The others
// come from memory.
func (s *Store) Page(session string, q store.PageQuery) []store.PageEntry {
	if q.Since.IsZero() || !s.queue(op{}) {
		return s.mem.Page(session, q)
	}
	page, err := s.page(session, q)
	if err != nil {
		s.warn("read", "sqlite store: read failed; answering from memory", "session", session, "err", err)
		return s.mem.Page(session, q)
	}
	return page
}

// The queries of Page. The kinds are those of store.EventRunSummary and
// store.EventWindowSummary; results_by_session_time has the order.
const (
	// pageQuery reads the summaries of a session after a position.
	pageQuery = `SELECT ` + columns + ` FROM results WHERE session = ? AND kind IN (1, 2) AND (time_ns, id) > (?, ?) ORDER BY time_ns, id LIMIT ?`
	// lastQuery reads the summaries of a session since a time and before a
	// position, the latest first.
	lastQuery = `SELECT ` + columns + ` FROM results WHERE session = ? AND kind IN (1, 2) AND time_ns >= ? AND (time_ns, id) < (?, ?) ORDER BY time_ns DESC, id DESC LIMIT ?`
)

// page is Page from the database.
func (s *Store) page(session string, q store.PageQuery) ([]store.PageEntry, error) {
	// UnixNano wraps outside the timestamps SQLite can store.
	earliest, latest := time.Unix(0, math.MinInt64), time.Unix(0, math.MaxInt64)
	if q.Since.After(latest) {
		return nil, nil
	}
	if q.Since.Before(earliest) {
		q.Since = earliest
	}
	if q.After == (store.Position{}) && q.Last > 0 {
		return s.tail(session, q)
	}
	// IDs begin at 1: this is before every result of the time Since.
	after := store.Position{Time: q.Since.UnixNano()}
	if q.After != (store.Position{}) && q.After.Time >= after.Time {
		after = q.After
	}
	var out []store.PageEntry
	// More than one round only for results that cannot be decoded.
	for len(out) < q.Limit {
		limit := q.Limit - len(out)
		read, err := s.read(pageQuery, session, after.Time, after.ID, limit)
		if err != nil {
			return nil, err
		}
		for _, r := range read {
			after = store.Position{Time: r.e.Time.UnixNano(), ID: r.id}
			ok, err := s.decode(&r)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, store.PageEntry{Event: r.e, Position: after})
			}
		}
		if len(read) < limit {
			break
		}
	}
	return out, nil
}

// tail is the first page of the last q.Last summaries of session since
// q.Since. They are counted as they are decoded, from the latest back: a
// result that cannot be decoded is not one of them, so that an earlier one
// takes its place.
func (s *Store) tail(session string, q store.PageQuery) ([]store.PageEntry, error) {
	var page []store.PageEntry // the latest first
	before := store.Position{Time: math.MaxInt64, ID: math.MaxInt64}
	for left := q.Last; left > 0 && q.Limit > 0; {
		limit := min(left, q.Limit)
		read, err := s.read(lastQuery, session, q.Since.UnixNano(), before.Time, before.ID, limit)
		if err != nil {
			return nil, err
		}
		for _, r := range read {
			before = store.Position{Time: r.e.Time.UnixNano(), ID: r.id}
			ok, err := s.decode(&r)
			if err != nil {
				return nil, err
			}
			if ok {
				page = append(page, store.PageEntry{Event: r.e, Position: before})
				left--
			}
		}
		// The page is the earliest of them: those read last.
		page = slices.Delete(page, 0, max(len(page)-q.Limit, 0))
		if len(read) < limit {
			break
		}
	}
	slices.Reverse(page)
	return page, nil
}

// Delete implements store.Store: the session's results go from memory at
// once and from the database in order with the writes queued before. When the
// database refuses, the writer tries again with every batch that writes, every
// sweep and at Close. While another process holds the lock of the database,
// only the first Delete waits for it: a caller that deletes many sessions would
// wait with each of them.
func (s *Store) Delete(session string) {
	s.mem.Delete(session)
	o := op{deleted: session}
	if !s.locked.Load() {
		s.queue(o)
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.closed {
		s.ops <- o
	}
}

// Stats returns the counters.
func (s *Store) Stats() Stats {
	return Stats{Written: s.written.Load(), Dropped: s.dropped.Load(), Failed: s.failed.Load()}
}

// Close writes what is queued and closes the database. Results published
// afterwards are dropped. It may be called more than once.
func (s *Store) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.ops)
	s.mu.Unlock()
	<-s.done
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("sqlite store: close: %w", err)
	}
	return nil
}

// queue hands o to the writer and waits until it and everything before it
// is done. It reports false when the store is closed.
func (s *Store) queue(o op) bool {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return false
	}
	o.done = make(chan struct{})
	s.ops <- o
	s.mu.RUnlock()
	<-o.done
	return true
}

// run is the writer: it commits the queued operations in batches and
// sweeps expired results, until Close closes ops.
func (s *Store) run() {
	defer close(s.done)
	defer s.deleteAgain(true)
	ticker := time.NewTicker(s.cfg.Sweep)
	defer ticker.Stop()
	for {
		select {
		case o, ok := <-s.ops:
			if !ok {
				return
			}
			s.batch(o)
		case <-ticker.C:
			s.deleteAgain(true)
			if err := s.sweep(); err != nil {
				s.warn("sweep", "sqlite store: retention sweep failed", "err", err)
			}
		}
	}
}

// batch applies first and whatever else is queued, up to batchSize, in one
// transaction, then wakes the callers waiting on them.
func (s *Store) batch(first op) {
	ops := []op{first}
loop:
	for len(ops) < batchSize {
		select {
		case o, ok := <-s.ops:
			if !ok {
				break loop
			}
			ops = append(ops, o)
		default:
			break loop
		}
	}
	// A reader that waits for the writer needs no lock: do not wait for one.
	if slices.ContainsFunc(ops, func(o op) bool { return o.event != nil || o.deleted != "" || o.sweep }) {
		s.deleteAgain(false)
	}
	for rest := ops; len(rest) > 0; {
		n, err := s.apply(rest)
		if err != nil {
			s.warn("write", "sqlite store: write failed; results not kept", "err", err)
		}
		rest = rest[n:]
	}
	for _, o := range ops {
		if o.done != nil {
			close(o.done)
		}
	}
}

// apply writes ops in one transaction and returns how many of them it dealt
// with. A result that cannot be encoded or inserted is counted and skipped; a
// failed commit loses the batch. An error that ends the transaction loses what
// came before it: the operations after it need a new one.
func (s *Store) apply(ops []op) (int, error) {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.countFailed(ops)
		s.notDeleted(ops, err)
		return len(ops), err
	}
	var (
		written uint64
		errs    []error
		// The descriptions this transaction writes are known to the
		// caches only once it commits.
		pending = map[weak.Pointer[store.SessionInfo]]int64{}
	)
	for i, o := range ops {
		var err error
		switch {
		case o.event != nil:
			if err = s.insert(ctx, tx, o.event, pending); err != nil {
				s.failed.Add(1)
			} else {
				written++
			}
		case o.deleted != "" && s.locked.Load():
			// Do not wait for the lock again.
			s.notDeleted(ops[i:i+1], nil)
		case o.deleted != "":
			if _, err = tx.ExecContext(ctx, `DELETE FROM results WHERE session = ?`, o.deleted); err != nil {
				s.notDeleted(ops[i:i+1], err)
			}
		case o.sweep:
			// Done after the commit, outside the transaction.
		}
		if err == nil {
			continue
		}
		errs = append(errs, err)
		if endsTransaction(err) {
			_ = tx.Rollback()
			s.failed.Add(written)
			s.notDeleted(ops[:i], err)
			return i + 1, errors.Join(errs...)
		}
	}
	if err := tx.Commit(); err != nil {
		s.failed.Add(written)
		s.notDeleted(ops, err)
		return len(ops), errors.Join(append(errs, err)...)
	}
	s.written.Add(written)
	s.remember(pending)
	for _, o := range ops {
		if o.sweep {
			errs = append(errs, s.sweep())
		}
	}
	return len(ops), errors.Join(errs...)
}

// notDeleted notes the deletions of ops, which failed with err or, if it is
// nil, were not tried.
func (s *Store) notDeleted(ops []op, err error) {
	for _, o := range ops {
		if o.deleted != "" {
			s.undeleted[o.deleted] = s.lastID
			if lockedOut(err) {
				s.locked.Store(true)
			}
			s.cfg.Logger.Warn("sqlite store: results of a deleted session not deleted; will be tried again", "session", o.deleted)
		}
	}
}

// deleteAgain catches up on the deletions that failed. It spares the results
// that a session of the same name has had since. A lock ends the attempt. What
// else fails may be the matter of one session, such as a long history that does
// not fit on a nearly full disk. The others are then tried too if all is set.
// Otherwise their turn comes later: a full disk would refuse each of them, and
// that takes too long to do it with every batch.
func (s *Store) deleteAgain(all bool) {
	locked := false
	for name, last := range s.undeleted {
		if _, err := s.db.Exec(`DELETE FROM results WHERE session = ? AND id <= ?`, name, last); err != nil {
			s.warn("delete", "sqlite store: results of a deleted session still in the database", "session", name, "err", err)
			if locked = lockedOut(err); locked || !all {
				break
			}
			continue
		}
		delete(s.undeleted, name)
	}
	s.locked.Store(locked)
}

func (s *Store) countFailed(ops []op) {
	for _, o := range ops {
		if o.event != nil {
			s.failed.Add(1)
		}
	}
}

// insert writes one result, with its session description.
func (s *Store) insert(ctx context.Context, tx *sql.Tx, e *store.Event, pending map[weak.Pointer[store.SessionInfo]]int64) error {
	infoID, err := s.infoID(ctx, tx, e.Session, pending)
	if err != nil {
		return err
	}
	data, err := encodePayload(s.payload, e)
	if err != nil {
		return fmt.Errorf("encode result of %q: %w", e.Session.Name, err)
	}
	// SQLite gives the id after the highest there is, and so the ids of the
	// last results again once these are deleted. That must not happen as long
	// as a deletion is pending that goes up to such an id.
	var id any
	if len(s.undeleted) > 0 {
		id = s.lastID + 1
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO results (id, session, kind, time_ns, run_id, sid, info_id, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, e.Session.Name, int(e.Kind), e.Time.UnixNano(), e.RunID, e.SID, infoID, data)
	if err != nil {
		return err
	}
	n, err := res.LastInsertId()
	s.lastID = max(s.lastID, n) // lower when the last results have been deleted
	return err
}

// infoID returns the row of a session description, writing it the first
// time. Equal descriptions share a row. A row written now goes in pending,
// which the caches take over once the transaction commits.
func (s *Store) infoID(ctx context.Context, tx *sql.Tx, info *store.SessionInfo, pending map[weak.Pointer[store.SessionInfo]]int64) (int64, error) {
	key := weak.Make(info)
	if id, ok := s.infoIDs[key]; ok {
		return id, nil
	}
	if id, ok := pending[key]; ok {
		return id, nil
	}
	data, digest, err := encodeInfo(info, s.cfg.Definitions)
	if err != nil {
		s.warn("definition", "sqlite store: session definition not kept", "err", err)
		if data == nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO infos (digest, data) VALUES (?, ?)`, digest, data); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM infos WHERE digest = ?`, digest).Scan(&id); err != nil {
		return 0, err
	}
	pending[key] = id
	return id, nil
}

// remember takes the descriptions of a committed transaction into the
// caches: the writer's, and the readers', where the publisher's description
// is the one readers see too.
func (s *Store) remember(written map[weak.Pointer[store.SessionInfo]]int64) {
	if len(written) == 0 {
		return
	}
	if len(s.infoIDs) > maxCached {
		pruneWriterCache(s.infoIDs)
	}
	maps.Copy(s.infoIDs, written)
	s.infosMu.Lock()
	defer s.infosMu.Unlock()
	for key, id := range written {
		if cur, ok := s.infos[id]; !ok || cur.Value() == nil {
			s.infos[id] = key
		}
	}
	if len(s.infos) > maxCached {
		pruneReaderCache(s.infos)
	}
}

// maxCached is the size of a description cache above which its entries of
// collected descriptions are dropped.
const maxCached = 1024

// pruneWriterCache drops the entries of collected descriptions.
func pruneWriterCache(m map[weak.Pointer[store.SessionInfo]]int64) {
	maps.DeleteFunc(m, func(k weak.Pointer[store.SessionInfo], _ int64) bool { return k.Value() == nil })
}

// pruneReaderCache drops the entries of collected descriptions.
func pruneReaderCache(m map[int64]weak.Pointer[store.SessionInfo]) {
	maps.DeleteFunc(m, func(_ int64, v weak.Pointer[store.SessionInfo]) bool { return v.Value() == nil })
}

// columns are the columns read reads, in its order.
const columns = `id, kind, time_ns, run_id, sid, info_id, data, session`

// row is one result as read, before its description is resolved.
type row struct {
	id      int64
	e       store.Event
	infoID  int64
	data    []byte
	session string
}

// query reads results, without those that cannot be decoded.
func (s *Store) query(q string, args ...any) ([]store.Event, error) {
	read, err := s.read(q, args...)
	if err != nil {
		return nil, err
	}
	var out []store.Event
	for _, r := range read {
		ok, err := s.decode(&r)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r.e)
		}
	}
	return out, nil
}

// read reads rows to the end: the one connection serves their descriptions
// next. The times read are in UTC, whatever the time zone of the host.
func (s *Store) read(q string, args ...any) ([]row, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	var read []row
	for rows.Next() {
		var (
			r    row
			kind int
			ns   int64
		)
		if err := rows.Scan(&r.id, &kind, &ns, &r.e.RunID, &r.e.SID, &r.infoID, &r.data, &r.session); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.e.Kind, r.e.Time = store.EventKind(kind), time.Unix(0, ns).UTC() //nolint:gosec // G115: kinds written from store.EventKind
		read = append(read, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return read, nil
}

// decode completes the event of r, sharing one SessionInfo per description. It
// reports false, with a warning, for a payload that cannot be read.
func (s *Store) decode(r *row) (bool, error) {
	var err error
	if r.e.Session, err = s.info(r.infoID); err != nil {
		return false, err
	}
	if err := decodePayload(&r.e, r.data); err != nil {
		s.warn("decode", "sqlite store: unreadable result skipped", "session", r.session, "err", err)
		return false, nil
	}
	return true, nil
}

// info returns the shared description of row id, reading it while no one
// holds it. The database is read without infosMu: the writer, holding the
// one connection, may need it.
func (s *Store) info(id int64) (*store.SessionInfo, error) {
	if info := s.cached(id); info != nil {
		return info, nil
	}
	var data []byte
	if err := s.db.QueryRow(`SELECT data FROM infos WHERE id = ?`, id).Scan(&data); err != nil {
		return nil, fmt.Errorf("session description %d: %w", id, err)
	}
	info, err := decodeInfo(data, s.cfg.Definitions)
	if err != nil {
		s.warn("definition", "sqlite store: session definition not restored", "err", err)
		if info == nil {
			return nil, err
		}
	}
	s.infosMu.Lock()
	defer s.infosMu.Unlock()
	// Another reader or the writer may have shared one meanwhile.
	if cur := s.infos[id].Value(); cur != nil {
		return cur, nil
	}
	s.infos[id] = weak.Make(info)
	if len(s.infos) > maxCached {
		pruneReaderCache(s.infos)
	}
	return info, nil
}

// cached returns the shared description of row id, or nil.
func (s *Store) cached(id int64) *store.SessionInfo {
	s.infosMu.Lock()
	defer s.infosMu.Unlock()
	return s.infos[id].Value()
}

// deleteUnusedInfos deletes the descriptions no result uses.
const deleteUnusedInfos = `DELETE FROM infos WHERE id NOT IN (SELECT info_id FROM results)`

// sweep deletes the results older than the retention and the descriptions
// no result uses, and warns when the files outgrow Config.MaxSize.
func (s *Store) sweep() error {
	var errs []error
	if s.cfg.Retention > 0 {
		cutoff := s.cfg.Now().Add(-s.cfg.Retention).UnixNano()
		if _, err := s.db.Exec(`DELETE FROM results WHERE time_ns < ?`, cutoff); err != nil {
			errs = append(errs, err)
		}
	}
	if _, err := s.db.Exec(deleteUnusedInfos); err != nil {
		errs = append(errs, err)
	}
	// The writer's cache may name deleted descriptions; ids are never reused.
	clear(s.infoIDs)
	s.infosMu.Lock()
	pruneReaderCache(s.infos)
	s.infosMu.Unlock()
	if size := s.fileSize(); s.cfg.MaxSize > 0 && size > s.cfg.MaxSize {
		s.cfg.Logger.Warn("sqlite store: result database above its size limit; shorten store.sqlite.retention",
			"path", s.cfg.Path, "size", size, "max_size", s.cfg.MaxSize)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("sqlite store: sweep: %w", err)
	}
	return nil
}

// fileSize returns the size of the database and its WAL.
func (s *Store) fileSize() int64 {
	var size int64
	for _, p := range []string{s.cfg.Path, s.cfg.Path + "-wal"} {
		if fi, err := os.Stat(p); err == nil {
			size += fi.Size()
		}
	}
	return size
}

// warn logs msg at most once per warnEvery for each topic.
func (s *Store) warn(topic, msg string, args ...any) {
	s.warnMu.Lock()
	now := time.Now()
	if last, ok := s.lastWarn[topic]; ok && now.Sub(last) < warnEvery {
		s.warnMu.Unlock()
		return
	}
	s.lastWarn[topic] = now
	s.warnMu.Unlock()
	s.cfg.Logger.Warn(msg, args...)
}
