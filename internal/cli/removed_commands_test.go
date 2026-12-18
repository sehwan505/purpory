package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemovedModelDecisionCommandsHaveNoAliases(t *testing.T) {
	service := openCLIService(t, t.TempDir(), filepath.Join(t.TempDir(), "purpory.db"), "demo")
	for _, args := range [][]string{
		{"reconcile"}, {"request", "list"}, {"decision", "list"},
		{"model", "run", "old-model", "hello"},
		{"model", "select", "gate", "old-model"},
		{"model", "select", "reconcile", "old-model"},
		{"model", "install", "old-model", "reconcile"},
		{"model", "provider", "login", "openai-codex"},
		{"integration", "codex", "install"},
		{"preflight", "codex"},
		{"session-end", "codex"},
		{"session-end", "hermes", "--defer"},
		{"prepare", "--retain-input", "database"},
	} {
		if err := runCLI(context.Background(), service, args, strings.NewReader(""), io.Discard); err == nil {
			t.Fatalf("removed command accepted: %q", args)
		}
	}
	root := t.TempDir()
	database := filepath.Join(t.TempDir(), "purpory.db")
	for _, args := range [][]string{
		{"--root", root, "--db", database, "integration", "codex", "install"},
		{"--db", database, "setup", "--agent", "codex", root},
	} {
		if code := Run(args, strings.NewReader(""), io.Discard, io.Discard); code == 0 {
			t.Fatalf("removed CLI command accepted: %q", args)
		}
	}
}
