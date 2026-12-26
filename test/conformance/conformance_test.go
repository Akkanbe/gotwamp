package conformance

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "write docs/conformance/README.md and the compatibility table of docs/ops/interop.md again")

// TestInventory checks the data in docs/conformance, and that its README.md
// and the compatibility table in docs/ops/interop.md are what the data
// produces.
func TestInventory(t *testing.T) {
	dir := filepath.Join(repoRoot, "docs", "conformance")
	inv, err := loadInventory(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := loadTree(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range check(inv, tr) {
		t.Error(p)
	}
	if t.Failed() {
		return // totals of wrong data mean nothing
	}
	current(t, filepath.Join(dir, "README.md"), func(string) (string, error) { return render(inv, tr), nil })
	current(t, filepath.Join(repoRoot, "docs", "ops", "interop.md"), func(doc string) (string, error) { return withCompatibility(doc, inv) })
}

// current checks that generate does not change the file name, or with
// -update writes what it returns.
func current(t *testing.T, name string, generate func(string) (string, error)) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	want, err := generate(string(got))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == want {
		return
	}
	if !*update {
		t.Errorf("%s is stale: run go test ./test/conformance -update", name)
		return
	}
	if err := os.WriteFile(name, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
}
