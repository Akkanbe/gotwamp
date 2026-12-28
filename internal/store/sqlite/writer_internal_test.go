//declscope:namespace sqlite

package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/sender"
	"github.com/Akkanbe/gotwamp/internal/store"
)

var info = &store.SessionInfo{Name: "alpha", Mode: "light"}

func summary(at time.Time) store.Event {
	return store.Event{Kind: store.EventRunSummary, Time: at, Session: info, RunID: "r", Summary: &sender.Summary{}}
}

// TestWriterBehind holds the database so that the writer cannot commit:
// Publish drops what does not fit the buffer, warns once, and never blocks.
func TestWriterBehind(t *testing.T) {
	var log bytes.Buffer
	s, err := Open(Config{Path: filepath.Join(t.TempDir(), "r.db"), Buffer: 2, Logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(context.Background()) // the only connection
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 10 {
			s.Publish(summary(now.Add(time.Duration(i))))
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish blocked behind the writer")
	}
	_ = conn.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	st := s.Stats()
	if st.Dropped == 0 || st.Written+st.Dropped != 10 || strings.Count(log.String(), "writer behind") != 1 {
		t.Errorf("stats %+v; log %s", st, log.String())
	}
}

// TestSizeWarning checks the warning past MaxSize and a sweep asked through
// the queue.
func TestSizeWarning(t *testing.T) {
	var log bytes.Buffer
	s, err := Open(Config{Path: filepath.Join(t.TempDir(), "r.db"), MaxSize: 1, Logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !strings.Contains(log.String(), "above its size limit") {
		t.Errorf("no warning at Open: %s", log.String())
	}
	log.Reset()
	s.Publish(summary(time.Now()))
	if !s.queue(op{sweep: true}) || !strings.Contains(log.String(), "above its size limit") {
		t.Errorf("no warning after a sweep: %s", log.String())
	}
}

// TestDeleteWhileLocked: a deletion that another process keeps from the
// database is made up for once the lock is gone, and spares the results that
// the session, created again, has had since.
func TestDeleteWhileLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	now := time.Now()
	written(t, path, 10, now)
	var log bytes.Buffer
	cfg := Config{Path: path, Logger: slog.New(slog.NewTextHandler(&log, nil))}
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("PRAGMA busy_timeout = 10"); err != nil {
		t.Fatal(err)
	}
	// One of the results is from before the clock was set back.
	s.Publish(summary(now.Add(time.Hour)))
	other, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	lock := func(q string) {
		t.Helper()
		if _, err := other.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	lock("BEGIN IMMEDIATE")
	s.Delete("alpha")
	s.queue(op{sweep: true}) // still locked
	lock("ROLLBACK")
	s.Publish(summary(time.Now()))
	if n := len(s.Page("alpha", store.PageQuery{Since: now.Add(-time.Hour), Limit: 100})); n != 1 {
		t.Errorf("%d results, want the one since the deletion", n)
	}

	// Without another result, Close makes up for it.
	lock("BEGIN IMMEDIATE")
	s.Delete("alpha")
	lock("ROLLBACK")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(log.String(), `results of a deleted session not deleted; will be tried again" session=alpha`); n != 2 {
		t.Errorf("log: %s", log.String())
	}
	if s, err = Open(cfg); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Sessions(); len(got) != 0 {
		t.Errorf("sessions after reopening: %v", got)
	}
}

// TestDeleteManyWhileLocked: deleting many sessions waits once for the lock of
// another process, not once for each of them.
func TestDeleteManyWhileLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	var log bytes.Buffer
	s, err := Open(Config{Path: path, Logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	const busy = 300 * time.Millisecond
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA busy_timeout = %d", busy.Milliseconds())); err != nil {
		t.Fatal(err)
	}
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	publish := func(name string) {
		e := summary(time.Now())
		e.Session = &store.SessionInfo{Name: name}
		s.Publish(e)
	}
	for _, name := range names {
		publish(name)
	}
	s.queue(op{})
	other, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	for _, name := range names {
		s.Delete(name)
	}
	if d := time.Since(begin); d < busy || d > 5*busy {
		t.Errorf("deleting %d sessions took %v with a lock that is waited for %v", len(names), d, busy)
	}
	if _, err := other.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	publish("a") // after the deletion
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), `results of a deleted session not deleted; will be tried again" session=a`) {
		t.Errorf("log: %s", log.String())
	}
	if s, err = Open(Config{Path: path}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Sessions(); !slices.Equal(got, []string{"a"}) || len(s.Recent("a", 0)) != 1 {
		t.Errorf("sessions after reopening: %v, want a with the result since the deletion", got)
	}
}

// TestDeleteOneRefused: a deletion that the database keeps refusing, but not
// for a lock, keeps no other session in it.
func TestDeleteOneRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	var log bytes.Buffer
	s, err := Open(Config{Path: path, Logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	early, late := []string{"a", "b", "c", "d", "e"}, []string{"f", "g", "h", "i", "j", "k", "l", "m", "n", "o"}
	for _, name := range slices.Concat([]string{"bad"}, early, late) {
		e := summary(time.Now())
		e.Session = &store.SessionInfo{Name: name}
		s.Publish(e)
	}
	s.queue(op{})
	for _, q := range []string{
		`CREATE TRIGGER refuse BEFORE DELETE ON results WHEN old.session = 'bad' BEGIN SELECT RAISE(ABORT, 'refused'); END`,
		`PRAGMA busy_timeout = 10`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Delete("bad")
	for _, name := range early {
		s.Delete(name)
	}
	if n := strings.Count(log.String(), "will be tried again"); n != 1 || !strings.Contains(log.String(), "session=bad") {
		t.Errorf("%d deletions refused, want that of bad alone; log: %s", n, log.String())
	}

	// What a lock has held up is made up for by Close.
	other, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	for _, name := range late {
		s.Delete(name)
	}
	s.queue(op{})
	if _, err := other.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(Config{Path: path}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Sessions(); !slices.Equal(got, []string{"bad"}) {
		t.Errorf("sessions after reopening: %v, want bad alone", got)
	}
}

// TestDeletePendingIDs: the results since a deletion that is pending do not get
// the ids of results it covers, which it would take for old ones.
func TestDeletePendingIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	written(t, path, 10, time.Now())
	s, err := Open(Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	last := summary(time.Now())
	last.Session = &store.SessionInfo{Name: "beta"}
	s.Publish(last)
	s.queue(op{})
	for _, q := range []string{
		`CREATE TRIGGER refuse BEFORE DELETE ON results WHEN old.session = 'alpha' BEGIN SELECT RAISE(ABORT, 'refused'); END`,
		`DELETE FROM results WHERE session = 'beta'`, // as the retention does
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Delete("alpha")
	s.Publish(summary(time.Now()))
	s.queue(op{})
	if _, err := s.db.Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	s.queue(op{sweep: true})
	if n := len(s.Page("alpha", store.PageQuery{Since: time.Now().Add(-time.Hour), Limit: 100})); n != 1 {
		t.Errorf("%d results, want the one since the deletion", n)
	}
}

// TestDeletePending: a deletion made up for later spares the results of the
// session created again, from the time it was asked for on. Until then, reading
// does not wait for the lock of another process.
func TestDeletePending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	now := time.Now()
	written(t, path, 10, now)
	s, err := Open(Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	exec := func(db *sql.DB, q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(s.db, `CREATE TRIGGER refuse BEFORE DELETE ON results BEGIN SELECT RAISE(ABORT, 'refused'); END`)

	// The deletion waits in the queue while the new session has a result.
	conn, err := s.db.Conn(t.Context()) // the only connection
	if err != nil {
		t.Fatal(err)
	}
	waits := s.db.Stats().WaitCount
	s.ops <- op{}
	for s.db.Stats().WaitCount == waits { // until the writer waits for it
		time.Sleep(time.Millisecond)
	}
	deleted := make(chan struct{})
	go func() {
		defer close(deleted)
		s.Delete("alpha")
	}()
	for len(s.ops) == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(2 * time.Millisecond)
	s.Publish(summary(time.Now()))
	time.Sleep(2 * time.Millisecond)
	_ = conn.Close()
	<-deleted
	page := func() int {
		return len(s.Page("alpha", store.PageQuery{Since: now.Add(-time.Hour), Limit: 100}))
	}
	if n := page(); n != 11 {
		t.Fatalf("%d results with the deletion refused, want 11", n)
	}
	exec(s.db, "DROP TRIGGER refuse")

	exec(s.db, "PRAGMA busy_timeout = 60000")
	other, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	exec(other, "BEGIN IMMEDIATE")
	read := make(chan struct{})
	go func() {
		defer close(read)
		page()
	}()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Error("reading waits for the lock")
	}
	exec(other, "ROLLBACK")
	<-read

	s.queue(op{sweep: true})
	if n := page(); n != 1 {
		t.Errorf("%d results, want the one since the deletion", n)
	}
}

// TestTransactionEnded: a full disk ends the transaction. What came before is
// lost and counted as failed, the deletion is made up for, and the results that
// still fit are kept and counted as such.
func TestTransactionEnded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	now := time.Now()
	written(t, path, 2, now)
	s, err := Open(Config{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var pages int
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA max_page_count = %d", pages+2)); err != nil {
		t.Fatal(err)
	}
	result := func(name string, size int) op {
		return op{event: &store.Event{
			Kind: store.EventRunSummary, Time: now, RunID: strings.Repeat("x", size),
			Session: &store.SessionInfo{Name: name}, Summary: &sender.Summary{},
		}}
	}
	// The writer puts all of them in one batch, once it gets the connection.
	conn, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.ops <- op{}
	for len(s.ops) > 0 {
		time.Sleep(time.Millisecond)
	}
	for _, o := range []op{{deleted: "alpha"}, result("before", 1), result("large", 100_000), result("after", 1), result("last", 1)} {
		s.ops <- o
	}
	_ = conn.Close()
	s.queue(op{})            // the batch, or the next one
	s.queue(op{sweep: true}) // makes up for the deletion
	rows, err := s.query(`SELECT ` + columns + ` FROM results ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range rows {
		names = append(names, e.Session.Name)
	}
	if st := s.Stats(); !slices.Equal(names, []string{"after", "last"}) || st.Written != 2 || st.Failed != 2 {
		t.Errorf("results of %v, stats %+v, want those of after and last", names, st)
	}
}

// TestUnwritable counts results that cannot be encoded, and keeps a session
// whose definition cannot be encoded without it.
func TestUnwritable(t *testing.T) {
	codec := DefinitionCodec{
		Encode: func(any) ([]byte, error) { return nil, errors.New("no codec for this") },
		Decode: func([]byte) (any, error) { return nil, errors.New("unused") },
	}
	s, err := Open(Config{Path: filepath.Join(t.TempDir(), "r.db"), Definitions: codec, Retention: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bad := summary(time.Now())
	bad.Summary = nil
	s.Publish(bad)
	defined := &store.SessionInfo{Name: "beta", Definition: struct{}{}}
	s.Publish(store.Event{Kind: store.EventRunSummary, Time: time.Now(), Session: defined, Summary: &sender.Summary{}})
	got := s.Page("beta", store.PageQuery{Since: time.Now().Add(-time.Hour), Limit: 10})
	if st := s.Stats(); st.Failed != 1 || st.Written != 1 || len(got) != 1 {
		t.Errorf("stats %+v, beta %d results", st, len(got))
	}
	// Octets that are not JSON are kept as a string.
	raw := DefinitionCodec{Encode: func(any) ([]byte, error) { return []byte{0xff, 'x'}, nil }}
	if data, _, err := encodeInfo(defined, raw); err != nil || !bytes.Contains(data, []byte(`"definition":"`)) {
		t.Errorf("raw definition: %s, %v", data, err)
	}
	if _, err := decodeInfo([]byte("{"), codec); err == nil {
		t.Error("broken description decoded")
	}
	if info, err := decodeInfo([]byte(`{"name":"x","definition":{}}`), codec); err == nil || info == nil {
		t.Error("an undecodable definition should keep the description and report")
	}
	if err := decodePayload(&store.Event{Kind: store.EventPacket}, nil); err == nil {
		t.Error("packet payload decoded")
	}
	if _, err := encodePayload(newCompactPayload(), &store.Event{Kind: store.EventRunError}); err == nil {
		t.Error("error event without an error encoded")
	}
}
