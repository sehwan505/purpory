package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemovedCommandsHaveNoAliases(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	service := openCLIService(t, database, "demo")
	for _, args := range [][]string{
		{"reconcile"},
		{"request", "list"},
		{"decision", "list"},
		{"model", "run", "old-model", "hello"},
		{"model", "select", "gate", "old-model"},
		{"model", "select", "reconcile", "old-model"},
		{"model", "install", "old-model", "reconcile"},
		{"model", "provider", "login", "openai-codex"},
		{"integration", "codex", "install"},
		{"preflight", "codex"},
		{"session-end", "codex"},
		{"session-end", "hermes", "--defer"},
		{"prepare", "database"},
		{"session", "start", "s1"},
		{"path", "a", "b"},
		{"review", "list"},
		{"explore", "status"},
		{"explain", "a"},
		{"setup", "."},
		{"update"},
	} {
		if err := runCLI(context.Background(), service, args, strings.NewReader(""), io.Discard); err == nil {
			t.Fatalf("removed command accepted: %q", args)
		}
	}
	for _, args := range [][]string{
		{"--db", database, "integration", "codex", "install"},
		{"--db", database, "setup", t.TempDir()},
		{"--db", database, "project", "resolve"},
		{"--db", database, "--root", t.TempDir(), "query", "test"},
		{"--db", database, "--expect-project", "demo", "query", "test"},
	} {
		if code := Run(args, strings.NewReader(""), io.Discard, io.Discard); code == 0 {
			t.Fatalf("removed CLI invocation accepted: %q", args)
		}
	}
}

func TestRemovedFlagsRejected(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	service := openCLIService(t, database, "demo")
	for _, args := range [][]string{
		{"remember", "--confirm", "a.b"},
		{"remember", "--batch", "-"},
		{"remember", "--batch", "changes.json", "--apply"},
		{"remember", "--apply", "a.b"},
		{"remember", "a.b", "--draft"},
		{"remember", "a.b", "--value", "x", "--draft"},
		{"query", "--scope", "memory", "test"},
		{"query", "--kind", "decision", "test"},
		{"query", "--prefix", "thesis", "test"},
		{"query", "--verified-only", "test"},
	} {
		if err := runCLI(context.Background(), service, args, strings.NewReader("[]"), io.Discard); err == nil {
			t.Fatalf("removed flag accepted: %q", args)
		}
	}
}
