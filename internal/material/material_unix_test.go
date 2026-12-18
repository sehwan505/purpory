//go:build !windows

package material

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDiscoverSkipsNonRegularFilesLikeFIFO(t *testing.T) {
	root := t.TempDir()
	regular := filepath.Join(root, "note.txt")
	if err := os.WriteFile(regular, []byte("regular content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(root, "pipe.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}

	items, err := Discover(context.Background(), root)
	if err != nil || len(items) != 1 || items[0].URI != "file:note.txt" {
		t.Fatalf("Discover did not skip FIFO cleanly: %#v %v", items, err)
	}
	_, canonical, err := DiscoverPath(context.Background(), root)
	if err != nil || len(canonical) != 1 {
		t.Fatalf("DiscoverPath did not skip FIFO cleanly: %#v %v", canonical, err)
	}
}
