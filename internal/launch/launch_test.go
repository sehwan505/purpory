package launch

import (
	"path/filepath"
	"testing"
)

func TestParseAllowsRuntimeFlagsAroundCommandArguments(t *testing.T) {
	database := filepath.Join(t.TempDir(), "context.db")
	config, err := Parse([]string{"remember", "decision.database", "--db", database, "--project", "demo", "--value", "SQLite"})
	if err != nil {
		t.Fatal(err)
	}
	if config.DBPath != database || config.ProjectID != "demo" || len(config.Args) != 4 {
		t.Fatalf("unexpected runtime arguments: %#v", config)
	}
}
