package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileTreeTracksAgentChanges(t *testing.T) {
	root := t.TempDir()
	must := func(err error) { t.Helper(); if err != nil { t.Fatal(err) } }
	must(os.MkdirAll(filepath.Join(root, "src"), 0o755))
	must(os.MkdirAll(filepath.Join(root, "node_modules", "x"), 0o755))
	must(os.WriteFile(filepath.Join(root, "src", "old.go"), []byte("package x"), 0o644))
	must(os.WriteFile(filepath.Join(root, "README.md"), []byte("hi"), 0o644))

	ft := newFileTree(root)
	for _, e := range ft.entries {
		if strings.HasPrefix(e.Path, "node_modules") { t.Fatalf("node_modules should be skipped: %s", e.Path) }
	}
	// dirs first, then files
	if ft.entries[0].Path != "src" { t.Fatalf("first entry = %q, want src", ft.entries[0].Path) }
	if n := len(ft.visible()); n != 2 { t.Fatalf("collapsed tree should show 2 rows, got %d", n) }

	// simulate the agent writing files
	must(os.MkdirAll(filepath.Join(root, "src", "lib"), 0o755))
	must(os.WriteFile(filepath.Join(root, "src", "lib", "new.go"), []byte("package lib"), 0o644))
	future := time.Now().Add(2 * time.Second)
	must(os.Chtimes(filepath.Join(root, "src", "old.go"), future, future))
	ft.scan()

	created, changed := ft.changedCount()
	if created != 1 || changed != 1 { t.Fatalf("created=%d changed=%d, want 1/1", created, changed) }
	if !ft.expanded["src"] || !ft.expanded["src/lib"] { t.Fatalf("parents of changed files should auto-expand: %v", ft.expanded) }

	// user collapses src; a later scan must not re-open it
	ft.selectPath("src")
	ft.toggle(nil)
	ft.scan()
	if ft.expanded["src"] { t.Fatalf("auto-expand should happen only once") }

	// opening a file returns it
	ft.expanded["src"] = true
	ft.selectPath("src/old.go")
	if e, isFile := ft.toggle(nil); !isFile || e.Path != "src/old.go" { t.Fatalf("toggle on file = %v %v", e.Path, isFile) }

	out := ft.render(30, 12, true)
	if !strings.Contains(out, "FILES") || !strings.Contains(out, "old.go") { t.Fatalf("render missing content:\n%s", out) }
	if lines := strings.Count(out, "\n") + 1; lines != 12 { t.Fatalf("render height = %d, want 12", lines) }

	if p := renderPreview(root, "src/old.go", 60); !strings.Contains(p, "package x") { t.Fatalf("preview: %q", p) }
}
