package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/project"
)

func TestVersionDoesNotRequireRegisteredProject(t *testing.T) {
	var output, errorOutput bytes.Buffer
	code := Run([]string{"--root", t.TempDir(), "--db", filepath.Join(t.TempDir(), "purpory.db"), "version"}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 || strings.TrimSpace(output.String()) != product.Version {
		t.Fatalf("version failed: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
}

func TestProjectMustBeRegisteredBeforeNormalCommands(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(t.TempDir(), "purpory.db")
	var output, errorOutput bytes.Buffer
	if code := Run([]string{"--root", root, "--db", database, "query", "anything"}, strings.NewReader(""), &output, &errorOutput); code == 0 {
		t.Fatal("query unexpectedly created a project")
	}
	if !strings.Contains(errorOutput.String(), "project is not registered") {
		t.Fatalf("missing registration guidance: %q", errorOutput.String())
	}

	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "add", "--id", "demo", "--name", "Demo", root}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project add failed: %s", errorOutput.String())
	}
	var registered project.Project
	if err := json.Unmarshal(output.Bytes(), &registered); err != nil || registered.ID != "demo" || registered.Name != "Demo" {
		t.Fatalf("unexpected registered project: %#v, %v", registered, err)
	}

	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--root", root, "--db", database, "query", "anything"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("registered project was not resolved: %s", errorOutput.String())
	}

	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "project", "remove", "demo"}, strings.NewReader(""), &output, &errorOutput); code != 0 || strings.TrimSpace(output.String()) != "true" {
		t.Fatalf("project remove failed: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--root", root, "--db", database, "query", "anything"}, strings.NewReader(""), &output, &errorOutput); code == 0 {
		t.Fatal("removed project still accepted commands")
	}
}

func TestProjectResolveAndExpectedProject(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(t.TempDir(), "purpory.db")
	registered, err := product.RegisterProject(context.Background(), root, database, "demo", "Demo")
	if err != nil {
		t.Fatal(err)
	}
	var output, errorOutput bytes.Buffer
	if code := Run([]string{"--root", root, "--db", database, "project", "resolve"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project resolve failed: %s", errorOutput.String())
	}
	var resolved project.Project
	if err := json.Unmarshal(output.Bytes(), &resolved); err != nil || resolved != registered {
		t.Fatalf("project resolve = %#v, %v; want %#v", resolved, err, registered)
	}

	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--root", root, "--db", database, "--expect-project", "demo", "remember", "--list"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("expected project failed: %s", errorOutput.String())
	}
	for _, test := range []struct {
		arguments []string
		code      int
	}{
		{[]string{"--root", root, "--db", database, "--expect-project", "other", "remember", "--list"}, 1},
		{[]string{"--root", root, "--db", database, "--project", "demo", "--expect-project", "demo", "remember", "--list"}, 2},
		{[]string{"--root", root, "--db", database, "--expect-project", "", "remember", "--list"}, 2},
		{[]string{"--root", root, "--db", database, "--expect-project", "demo", "update"}, 2},
	} {
		output.Reset()
		errorOutput.Reset()
		if code := Run(test.arguments, strings.NewReader(""), &output, &errorOutput); code != test.code {
			t.Fatalf("Run(%v) = %d, want %d: %s", test.arguments, code, test.code, errorOutput.String())
		}
	}
	t.Setenv("PURPORY_PROJECT_ID", "demo")
	if code := Run([]string{"--root", root, "--db", database, "--expect-project", "demo", "remember", "--list"}, strings.NewReader(""), &output, &errorOutput); code != 2 {
		t.Fatalf("environment override with --expect-project = %d, want 2", code)
	}
}

func TestIntegrationDoesNotRequireRegisteredProject(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("CODEX_HOME", directory)
	var output, errorOutput bytes.Buffer
	code := Run([]string{"--root", t.TempDir(), "--db", filepath.Join(t.TempDir(), "purpory.db"), "integration", "codex", "install"}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 || strings.TrimSpace(output.String()) != "installed" {
		t.Fatalf("integration install failed: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
	if _, err := os.Stat(filepath.Join(directory, "AGENTS.md")); err != nil {
		t.Fatalf("global AGENTS.md missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected hooks.json created: %v", err)
	}
}

func TestSetupMakesProjectAndAgentReady(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(t.TempDir(), "purpory.db")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Demo\nProject evidence.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	var output, errorOutput bytes.Buffer
	code := Run([]string{"--db", database, "setup", "--agent", "codex", root}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 || !strings.Contains(output.String(), "Purpory is ready.") || !strings.Contains(output.String(), "Indexed: 1 materials") {
		t.Fatalf("setup failed: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
	service, err := product.Open(context.Background(), root, database, "")
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	result, err := service.Query(context.Background(), "Project evidence", 5)
	if err != nil || len(result.Matches) == 0 {
		t.Fatalf("setup did not make project searchable: %#v %v", result, err)
	}
	t.Log("onboarding delivery: 1 setup command replaces project add + update + integration install")
}
