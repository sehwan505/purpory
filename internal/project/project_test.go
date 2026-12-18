package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequestedIDAndValidateID(t *testing.T) {
	t.Setenv("PURPORY_PROJECT_ID", "from-env")
	if got, err := RequestedID(" explicit "); err != nil || got != "explicit" {
		t.Fatalf("explicit ID not used: %q %v", got, err)
	}
	if got, err := RequestedID(""); err != nil || got != "from-env" {
		t.Fatalf("environment ID not used: %q %v", got, err)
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
	if got, err := MarkerProjectID(nested); err != nil || got != "" {
		t.Fatalf("directory .purpory was mistakenly treated as marker file: %q %v", got, err)
	}

	// Regular .purpory file with comments and blank lines.
	markerContent := "\n  # project marker\n\n  vestmora-research  \nignored-second-line\n"
	if err := os.WriteFile(filepath.Join(workspace, ".purpory"), []byte(markerContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := MarkerProjectID(nested); err != nil || got != "vestmora-research" {
		t.Fatalf("nested marker = %q, %v; want vestmora-research", got, err)
	}

	// Closer child marker overrides parent marker.
	if err := os.WriteFile(filepath.Join(workspace, "a", ".purpory"), []byte("child-proj\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := MarkerProjectID(nested); err != nil || got != "child-proj" {
		t.Fatalf("child marker = %q, %v; want child-proj", got, err)
	}

	// RequestedID priority: explicit > env > .purpory.
	t.Chdir(nested)
	t.Setenv("PURPORY_PROJECT_ID", "")
	if got, err := RequestedID(""); err != nil || got != "child-proj" {
		t.Fatalf("RequestedID from marker = %q, %v; want child-proj", got, err)
	}
	t.Setenv("PURPORY_PROJECT_ID", "env-proj")
	if got, err := RequestedID(""); err != nil || got != "env-proj" {
		t.Fatalf("env did not override marker: %q %v", got, err)
	}
	if got, err := RequestedID("flag-proj"); err != nil || got != "flag-proj" {
		t.Fatalf("explicit flag did not override env: %q %v", got, err)
	}
}

func TestMarkerProjectIDRejectsOversizedAndUnreadableFiles(t *testing.T) {
	// Oversized marker file (> 8 KiB) must return an error instead of truncating.
	oversizedDir := t.TempDir()
	oversized := strings.Repeat("# comment padding\n", 600) + "actual-project\n"
	if len(oversized) <= maxMarkerFileBytes {
		t.Fatalf("test fixture too small: %d bytes", len(oversized))
	}
	if err := os.WriteFile(filepath.Join(oversizedDir, ".purpory"), []byte(oversized), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := MarkerProjectID(oversizedDir); err == nil {
		t.Fatalf("oversized marker file accepted with %q", got)
	}

	// Unreadable regular marker file must return an error instead of silently falling back.
	if os.Geteuid() == 0 {
		return
	}
	unreadableDir := t.TempDir()
	markerPath := filepath.Join(unreadableDir, ".purpory")
	if err := os.WriteFile(markerPath, []byte("secret-proj\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(markerPath, 0o600) })
	if got, err := MarkerProjectID(unreadableDir); err == nil {
		t.Fatalf("unreadable marker file silently returned %q", got)
	}
}
