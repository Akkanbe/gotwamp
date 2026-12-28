//declscope:namespace sqlite

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Akkanbe/gotwamp/internal/store"
)

// written makes a database at path with n results ending at last.
func written(t *testing.T, path string, n int, last time.Time) {
	t.Helper()
	s, err := Open(Config{Path: path, Retention: -1})
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		s.Publish(summary(last.Add(time.Duration(i-n+1) * time.Second)))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// movedAside returns the files ResetCorrupt left next to path.
func movedAside(t *testing.T, path string) []string {
	t.Helper()
	files, err := filepath.Glob(path + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestLockedDatabase: a healthy database that another process holds is an
// error, not corruption: moving it aside would lose its results.
func TestLockedDatabase(t *testing.T) {
	t.Parallel() // waits for busy_timeout
	path := filepath.Join(t.TempDir(), "results.db")
	now := time.Now()
	written(t, path, 10, now)
	other, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetMaxOpenConns(1)
	ctx := context.Background()
	for _, q := range []string{"PRAGMA locking_mode = EXCLUSIVE", "BEGIN EXCLUSIVE", "CREATE TABLE held (x)"} {
		if _, err := other.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(Config{Path: path, ResetCorrupt: true})
	if err == nil {
		_ = s.Close()
	}
	if err == nil || errors.Is(err, ErrCorrupt) {
		t.Errorf("locked database: err = %v, want one that is not ErrCorrupt", err)
	}
	if files := movedAside(t, path); len(files) != 0 {
		t.Fatalf("healthy database moved aside: %v", files)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(Config{Path: path, ResetCorrupt: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := len(s.Page("alpha", store.PageQuery{Since: now.Add(-time.Hour), Limit: 100})); n != 10 {
		t.Errorf("%d results once unlocked, want 10", n)
	}
}

// TestNotOpenable: a path SQLite cannot open is not corruption either.
func TestNotOpenable(t *testing.T) {
	path := t.TempDir() // a directory
	if s, err := Open(Config{Path: path, ResetCorrupt: true}); err == nil || errors.Is(err, ErrCorrupt) {
		if s != nil {
			_ = s.Close()
		}
		t.Errorf("err = %v, want one that is not ErrCorrupt", err)
	}
	if files := movedAside(t, path); len(files) != 0 {
		t.Errorf("moved aside: %v", files)
	}
}

// TestDamagedIndex: an index that does not match its table passes the
// integrity check and fails the first sweep: that is corruption too.
func TestDamagedIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results.db")
	written(t, path, 10, time.Now().Add(-48*time.Hour))
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	var page, size int64
	err = db.QueryRow(`SELECT rootpage, page_size FROM sqlite_schema, pragma_page_size WHERE name = 'results_by_time'`).Scan(&page, &size)
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The first entry is at the end of the page, and its time ends it. An
	// octet of the time is inverted: a fixed value could be the one it has.
	octet := make([]byte, 1)
	_, err = f.ReadAt(octet, page*size-4)
	octet[0] ^= 0xff
	_, werr := f.WriteAt(octet, page*size-4)
	if err := errors.Join(err, werr, f.Close()); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Path: path, Retention: 24 * time.Hour}
	if s, err := Open(cfg); !errors.Is(err, ErrCorrupt) {
		if s != nil {
			_ = s.Close()
		}
		t.Fatalf("err = %v, want ErrCorrupt", err)
	}
	cfg.ResetCorrupt = true
	s, err := Open(cfg)
	if err != nil {
		t.Fatalf("with ResetCorrupt: %v", err)
	}
	defer s.Close()
	if files := movedAside(t, path); len(files) == 0 {
		t.Error("the damaged database was not moved aside")
	}
}

// TestPathCharacters: the characters special in a URI are ordinary in the
// path of the database.
func TestPathCharacters(t *testing.T) {
	for _, name := range []string{"a#b.db", "a?b.db", "a%41.db", "a b&c=d.db"} {
		path := filepath.Join(t.TempDir(), name)
		written(t, path, 1, time.Now())
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	// The path of a healthy database, written another way.
	path := filepath.Join(t.TempDir(), "results.db")
	written(t, path, 3, time.Now())
	for _, same := range []string{"/" + path, "//" + path, filepath.Dir(path) + "//results.db"} {
		s, err := Open(Config{Path: same, ResetCorrupt: true})
		if err != nil {
			t.Fatalf("%s: %v; moved aside: %v", same, err, movedAside(t, path))
		}
		if n := len(s.Recent("alpha", 0)); n != 3 {
			t.Errorf("%s: %d results, want 3", same, n)
		}
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}
	// A relative path is relative, as for any other file.
	t.Chdir(filepath.Dir(path))
	written(t, "rel?.db", 0, time.Now())
	if _, err := os.Stat("rel?.db"); err != nil {
		t.Error(err)
	}
}

// TestSweepPlan: the sweep does not read the whole results table, which
// holds up the writer and the readers of a large database.
func TestSweepPlan(t *testing.T) {
	s, err := Open(Config{Path: filepath.Join(t.TempDir(), "results.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN " + deleteUnusedInfos)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
		if strings.HasPrefix(detail, "SCAN results") {
			t.Errorf("full scan: %s", detail)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkSweep is an hourly sweep that finds one unused description among
// 100,000 results.
func BenchmarkSweep(b *testing.B) {
	s, err := Open(Config{Path: filepath.Join(b.TempDir(), "results.db"), Retention: -1})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	insert := func(q string, args ...any) {
		if _, err := s.db.Exec(q, args...); err != nil {
			b.Fatal(err)
		}
	}
	insert(`INSERT INTO infos (id, digest, data) VALUES (1, 'used', '{}')`)
	insert(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 100000)
		INSERT INTO results (session, kind, time_ns, run_id, info_id, data) SELECT 's', 1, i, 'r', 1, randomblob(500) FROM n`)
	for b.Loop() {
		insert(`INSERT INTO infos (digest, data) VALUES ('unused', '{}')`)
		if err := s.sweep(); err != nil {
			b.Fatal(err)
		}
	}
}

// TestLoadAfterStepBack: the results of before a step back of the clock are not
// the most recent ones after a restart, although their times are the latest.
func TestLoadAfterStepBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	cfg := Config{Path: path, History: 5}
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, r := range []struct {
		n     int
		run   string
		ahead time.Duration
	}{{5, "before", 24 * time.Hour}, {3, "after", 0}} {
		for i := range r.n {
			e := summary(now.Add(r.ahead + time.Duration(i)*time.Second))
			e.RunID = r.run + strconv.Itoa(i)
			s.Publish(e)
		}
	}
	runs := func() (ids []string) {
		for _, e := range s.Recent("alpha", 0) {
			ids = append(ids, e.RunID)
		}
		return ids
	}
	want := []string{"before3", "before4", "after0", "after1", "after2"}
	if got := runs(); !slices.Equal(got, want) {
		t.Fatalf("before the restart: %v, want %v", got, want)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(cfg); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := runs(); !slices.Equal(got, want) {
		t.Errorf("after the restart: %v, want %v", got, want)
	}
}
