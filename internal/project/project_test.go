package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRequestedIDAndValidateID(t *testing.T) {
	t.Setenv("PURPORY_PROJECT_ID", "from-env")
	if got := RequestedID(" explicit "); got != "explicit" {
		t.Fatalf("explicit ID not used: %q", got)
	}
	if got := RequestedID(""); got != "from-env" {
		t.Fatalf("environment ID not used: %q", got)
	}
	if got, err := ValidateID(" demo "); err != nil || got != "demo" {
		t.Fatalf("valid ID rejected: %q %v", got, err)
	}
	if _, err := ValidateID("bad id"); err == nil {
		t.Fatal("whitespace ID accepted")
	}
}

func TestMarkerProjectIDResolution(t *testing.T) {
	root := t.TempDir()
	// Directory named .purpory (like ~/.purpory) must be ignored.
	if err := os.Mkdir(filepath.Join(root, ".purpory"), 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "workspace")
	nested := filepath.Join(workspace, "a", "b")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := MarkerProjectID(nested); got != "" {
		t.Fatalf("directory .purpory was mistakenly treated as marker file: %q", got)
	}

	// Regular .purpory file with comments and blank lines.
	markerContent := "\n  # project marker\n\n  vestmora-research  \nignored-second-line\n"
	if err := os.WriteFile(filepath.Join(workspace, ".purpory"), []byte(markerContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := MarkerProjectID(nested); got != "vestmora-research" {
		t.Fatalf("nested marker = %q, want vestmora-research", got)
	}

	// Closer child marker overrides parent marker.
	if err := os.WriteFile(filepath.Join(workspace, "a", ".purpory"), []byte("child-proj\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := MarkerProjectID(nested); got != "child-proj" {
		t.Fatalf("child marker = %q, want child-proj", got)
	}

	// RequestedID priority: explicit > env > .purpory.
	t.Chdir(nested)
	t.Setenv("PURPORY_PROJECT_ID", "")
	if got := RequestedID(""); got != "child-proj" {
		t.Fatalf("RequestedID from marker = %q, want child-proj", got)
	}
	t.Setenv("PURPORY_PROJECT_ID", "env-proj")
	if got := RequestedID(""); got != "env-proj" {
		t.Fatalf("env did not override marker: %q", got)
	}
	if got := RequestedID("flag-proj"); got != "flag-proj" {
		t.Fatalf("explicit flag did not override env: %q", got)
	}
}
