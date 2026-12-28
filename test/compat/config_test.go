//go:build compat

package compat

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// testConfig checks that the head takes the configuration files that the base
// takes: the examples of both trees, and what gotwamp config resolve of the
// base makes of them and of its defaults, which has every key.
//
//declscope:shared // TestCompat runs it
func testConfig(t *testing.T, accepted *acceptedDifferences, base, head version) {
	examples := configExamples(t, "../..")
	if len(examples) == 0 {
		t.Fatal("no example in deploy/: they have moved")
	}
	// build-base.sh leaves those of the base there. A change that makes the
	// head refuse a key may take the key out of the examples too.
	old := configExamples(t, filepath.Join(base.dir, "examples"))
	if len(old) == 0 {
		t.Logf("%s/examples has no examples of the base: only those of this tree are tried", base.dir)
	}
	keys, _ := daemonKeys(t)
	check := func(name, id string, text []byte) {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "gotwampd.yaml")
			if err := os.WriteFile(file, configKeysFile.ReplaceAll(text, []byte("${1}"+keys)), 0o600); err != nil {
				t.Fatal(err)
			}
			if o := base.run(t, "config", "validate", "-f", file); o.exit != 0 {
				t.Skipf("the base does not take it:\n%s%s", o.stdout, o.stderr)
			}
			if o := head.run(t, "config", "validate", "-f", file); o.exit != 0 {
				accepted.differ(t, "config "+id, "the base takes the file, and here it is refused:\n%s%s", o.stdout, o.stderr)
			}
			t.Run("resolved", func(t *testing.T) { testConfigResolved(t, accepted, base, head, id, file) })
		})
	}
	for _, path := range slices.Sorted(maps.Keys(examples)) {
		check(path, path, examples[path])
	}
	for _, path := range slices.Sorted(maps.Keys(old)) {
		if !bytes.Equal(old[path], examples[path]) {
			check("base/"+path, path, old[path])
		}
	}
	t.Run("defaults", func(t *testing.T) {
		empty := filepath.Join(t.TempDir(), "empty.yaml")
		if err := os.WriteFile(empty, []byte("version: 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		testConfigResolved(t, accepted, base, head, "defaults", empty)
	})
}

// testConfigResolved checks that the head takes what the base resolves from
// a file.
func testConfigResolved(t *testing.T, accepted *acceptedDifferences, base, head version, id, file string) {
	t.Helper()
	o := base.run(t, "config", "resolve", "-f", file)
	if o.exit != 0 {
		t.Skipf("the base does not resolve it: exit status %d\n%s", o.exit, o.stderr)
	}
	resolved := filepath.Join(t.TempDir(), "resolved.yaml")
	if err := os.WriteFile(resolved, o.stdout, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := head.run(t, "config", "validate", "-f", resolved); o.exit != 0 {
		accepted.differ(t, "config "+id+" resolved", "the output of gotwamp config resolve of the base is refused:\n%s%s", o.stdout, o.stderr)
	}
}

// configKeysFile is a keys file that an example names. It is on the host the
// example is for, and gotwamp looks whether it is there.
var configKeysFile = regexp.MustCompile(`(keys_file: *)/\S+`)

// configVersion tells a configuration of gotwampd from the other YAML files.
var configVersion = regexp.MustCompile(`(?m)^version: 1$`)

// configExamples returns the configurations of gotwampd under deploy/ of root,
// by their path from root. There are none when it does not exist.
func configExamples(t *testing.T, root string) map[string][]byte {
	t.Helper()
	examples := map[string][]byte{}
	err := fs.WalkDir(os.DirFS(root), "deploy", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" {
			return err
		}
		b, err := os.ReadFile(filepath.Join(root, path))
		if configVersion.Match(b) {
			examples[path] = b
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return examples
}
