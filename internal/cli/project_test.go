package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/project"
)

func TestVersionAndHelpDoNotRequireProject(t *testing.T) {
	var output, errorOutput bytes.Buffer
	code := Run([]string{"--db", filepath.Join(t.TempDir(), "purpory.db"), "version"}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 || strings.TrimSpace(output.String()) != product.Version {
		t.Fatalf("version failed: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	code = Run([]string{"--help"}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 || !strings.Contains(output.String(), "ingest") || !strings.Contains(output.String(), "link") || !strings.Contains(output.String(), "get") {
		t.Fatalf("help output unexpected: code=%d stdout=%q", code, output.String())
	}
}

func TestProjectAddListUseRemoveAndSelectionPriority(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	var output, errorOutput bytes.Buffer

	// Unregistered DB rejects project-scoped commands cleanly.
	if code := Run([]string{"--db", database, "query", "anything"}, strings.NewReader(""), &output, &errorOutput); code == 0 {
		t.Fatal("query succeeded with no project")
	}
	if !strings.Contains(errorOutput.String(), "project is not registered") {
		t.Fatalf("missing guidance: %q", errorOutput.String())
	}

	// Add first project without any directory or Git repo.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "add", "research", "--name", "Research Notes", "--desc", "Investment and domain research"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project add failed: %s", errorOutput.String())
	}
	var added project.Project
	if err := json.Unmarshal(output.Bytes(), &added); err != nil || added.ID != "research" || added.Name != "Research Notes" || added.Description != "Investment and domain research" {
		t.Fatalf("unexpected project add output: %#v %v", added, err)
	}

	// With exactly one registered project, commands auto-select it.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "remember", "thesis.core", "--kind", "decision", "--value", "Focus on free cash flow.", "--source", "reports/q4.md"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("single-project remember failed: %s", errorOutput.String())
	}

	// Adding a second project makes implicit selection ambiguous until `project use` or `--project`.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "add", "dev", "--name", "Dev"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("second project add failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "query", "cash flow"}, strings.NewReader(""), &output, &errorOutput); code == 0 {
		t.Fatal("ambiguous multi-project query unexpectedly succeeded")
	}

	// Set default project via `project use`.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "use", "research"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project use failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "query", "cash flow"}, strings.NewReader(""), &output, &errorOutput); code != 0 || !strings.Contains(output.String(), "Focus on free cash flow.") {
		t.Fatalf("default project query failed: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}

	// Explicit `--project` overrides default project.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "--project", "dev", "remember", "--list"}, strings.NewReader(""), &output, &errorOutput); code != 0 || strings.Contains(output.String(), "thesis.core") {
		t.Fatalf("explicit --project did not isolate project: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}

	// `project list` reports default and projects.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "list"}, strings.NewReader(""), &output, &errorOutput); code != 0 || !strings.Contains(output.String(), `"default": "research"`) {
		t.Fatalf("project list failed: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}

	// `project remove` unregisters project cleanly.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "remove", "dev"}, strings.NewReader(""), &output, &errorOutput); code != 0 || strings.TrimSpace(output.String()) != "true" {
		t.Fatalf("project remove failed: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}
}

func TestDotPurporyMarkerFileRoutingPriority(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	workspace := t.TempDir()
	nested := filepath.Join(workspace, "sub", "dir")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".purpory"), []byte("# workspace project\nalpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var output, errorOutput bytes.Buffer
	for _, id := range []string{"alpha", "beta"} {
		output.Reset()
		errorOutput.Reset()
		if code := Run([]string{"--db", database, "project", "add", id}, strings.NewReader(""), &output, &errorOutput); code != 0 {
			t.Fatalf("project add %s failed: %s", id, errorOutput.String())
		}
	}
	// Default project is beta, but .purpory marker selects alpha.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "use", "beta"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project use failed: %s", errorOutput.String())
	}

	t.Chdir(nested)
	t.Setenv("PURPORY_PROJECT_ID", "")

	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "remember", "alpha.note", "--value", "From marker"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("remember via .purpory failed: %s", errorOutput.String())
	}
	// Verify stored in alpha, not beta.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "--project", "alpha", "remember", "--list"}, strings.NewReader(""), &output, &errorOutput); code != 0 || !strings.Contains(output.String(), "alpha.note") {
		t.Fatalf("marker did not route to alpha: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "--project", "beta", "remember", "--list"}, strings.NewReader(""), &output, &errorOutput); code != 0 || strings.Contains(output.String(), "alpha.note") {
		t.Fatalf("marker leaked into beta: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}

	// PURPORY_PROJECT_ID overrides .purpory.
	t.Setenv("PURPORY_PROJECT_ID", "beta")
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "remember", "beta.note", "--value", "From env"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("remember via env failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "--project", "beta", "remember", "--list"}, strings.NewReader(""), &output, &errorOutput); code != 0 || !strings.Contains(output.String(), "beta.note") {
		t.Fatalf("env did not override marker: code=%d out=%q err=%q", code, output.String(), errorOutput.String())
	}
}
