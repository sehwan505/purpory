package material

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverAndDiff(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Demo")
	write("main.java", "class Main {}")
	write("build/output.txt", "ignored")
	write(".env", "SECRET=value")

	first, err := Discover(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].URI != "file:README.md" || first[0].MediaType != "text/markdown" {
		t.Fatalf("unexpected materials: %#v", first)
	}
	changes, changed := Diff(nil, first)
	if changes.Added != 2 || len(changed) != 2 {
		t.Fatalf("unexpected first diff: %#v, %#v", changes, changed)
	}

	write("README.md", "# Changed")
	if err := os.Remove(filepath.Join(root, "main.java")); err != nil {
		t.Fatal(err)
	}
	second, err := Discover(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	changes, changed = Diff(first, second)
	if changes.Modified != 1 || changes.Removed != 1 || len(changed) != 1 {
		t.Fatalf("unexpected second diff: %#v, %#v", changes, changed)
	}
	processed := append([]Material(nil), second...)
	processed[0].Processor = "text/v2"
	changes, changed = Diff(second, processed)
	if changes.Modified != 1 || len(changed) != 1 {
		t.Fatalf("processor change was not detected: %#v, %#v", changes, changed)
	}
}

func TestDiscoverPathSupportsSingleFile(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "notes.md")
	if err := os.WriteFile(file, []byte("# Notes\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base, materials, err := DiscoverPath(context.Background(), file)
	if err != nil || len(materials) != 1 || materials[0].URI != "file:notes.md" {
		t.Fatalf("single file discovery failed: base=%q materials=%#v err=%v", base, materials, err)
	}
	if _, err := Path(base, materials[0]); err != nil {
		t.Fatalf("material path resolution failed: %v", err)
	}
}

func TestPathRejectsEscapes(t *testing.T) {
	if _, err := Path(t.TempDir(), Material{URI: "file:../secret"}); err == nil {
		t.Fatal("escaping material URI was accepted")
	}
}
