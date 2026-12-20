package launch

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseGlobalFlagsBeforeSubcommandAndEqualsSyntax(t *testing.T) {
	database := filepath.Join(t.TempDir(), "context.db")

	config, err := Parse([]string{"--db=" + database, "--project=research", "remember", "note.cli", "--value", "--project", "--source", "docs.md"})
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"remember", "note.cli", "--value", "--project", "--source", "docs.md"}
	if config.DBPath != database || config.ProjectID != "research" || !reflect.DeepEqual(config.Args, wantArgs) {
		t.Fatalf("unexpected parse result: %#v", config)
	}

	// Subcommand value containing `--project` or `--db` must never be consumed as a global flag.
	config, err = Parse([]string{"--db", database, "query", "--", "--project"})
	if err != nil {
		t.Fatal(err)
	}
	wantQuery := []string{"query", "--", "--project"}
	if config.DBPath != database || config.ProjectID != "" || !reflect.DeepEqual(config.Args, wantQuery) {
		t.Fatalf("subcommand args corrupted: %#v", config)
	}

	// Leading `--` stops global flag parsing immediately.
	config, err = Parse([]string{"--", "--project", "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if config.ProjectID != "" || !reflect.DeepEqual(config.Args, []string{"--project", "demo"}) {
		t.Fatalf("leading -- did not stop parsing: %#v", config)
	}

	// Global --json before subcommand is extracted without touching subcommand args.
	config, err = Parse([]string{"--db", database, "--json", "--project", "research", "version"})
	if err != nil {
		t.Fatal(err)
	}
	if !config.JSON || config.ProjectID != "research" || !reflect.DeepEqual(config.Args, []string{"version"}) {
		t.Fatalf("global --json parse mismatch: %#v", config)
	}

	config, err = Parse([]string{"--json=false", "query", "--json", "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if config.JSON || !reflect.DeepEqual(config.Args, []string{"query", "--json", "hello"}) {
		t.Fatalf("--json=false parse mismatch: %#v", config)
	}

	if _, err := Parse([]string{"--json=maybe", "version"}); err == nil {
		t.Fatal("invalid --json value accepted")
	}
}
