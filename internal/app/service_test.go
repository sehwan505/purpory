package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sehwan505/purpory/internal/memory"
	"github.com/sehwan505/purpory/internal/project"
	"github.com/sehwan505/purpory/internal/store"
)

func openTestService(t *testing.T, database, id string) *Service {
	t.Helper()
	if _, err := AddProject(context.Background(), database, id, "", ""); err != nil {
		t.Fatal(err)
	}
	service, err := Open(context.Background(), database, id)
	if err != nil {
		t.Fatal(err)
	}
	service.credentials = newMemoryCredentials()
	t.Cleanup(func() { _ = service.Close() })
	return service
}

func TestOpenRequiresRegisteredProjectAndNoDirectory(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	if _, err := Open(context.Background(), database, ""); !errors.Is(err, project.ErrNotRegistered) {
		t.Fatalf("Open error = %v, want project not registered", err)
	}
	stored, err := store.Open(context.Background(), database)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Close()
	projects, err := stored.Projects(context.Background())
	if err != nil || len(projects) != 0 {
		t.Fatalf("implicit projects were stored: %#v, %v", projects, err)
	}
}

func TestRememberGetLinkAndOneStepQuery(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "context.db"), "demo")

	value := "Use SQLite for single-file local memory."
	source := "docs/adr-001.md"
	if _, err := service.Remember(ctx, "decision.database", memory.Decision, &value, &source); err != nil {
		t.Fatal(err)
	}
	related := "Run weekly vacuum via purpory maintenance."
	if _, err := service.Remember(ctx, "ops.maintenance", memory.Note, &related, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "decision.database", "ops.maintenance", "supports"); err != nil {
		t.Fatal(err)
	}

	got, err := service.Get(ctx, "decision.database")
	if err != nil || got.Memory == nil || got.Memory.Value == nil || *got.Memory.Value != value || got.Memory.Source == nil || *got.Memory.Source != source || len(got.Links) != 1 {
		t.Fatalf("get mismatch: %#v %v", got, err)
	}

	found, err := service.Query(ctx, "SQLite", 5)
	if err != nil || len(found.Matches) < 2 {
		t.Fatalf("query did not return memory and linked neighbor: %#v %v", found, err)
	}
	if found.Matches[0].Key != "decision.database" || found.Matches[0].Value != value || found.Matches[0].Source != source {
		t.Fatalf("query did not return 1-step value and source: %#v", found.Matches[0])
	}
	foundLinked := false
	for _, match := range found.Matches {
		if match.Key == "ops.maintenance" {
			foundLinked = true
		}
	}
	if !foundLinked {
		t.Fatalf("linked memory was not surfaced by PPR: %#v", found.Matches)
	}

	removed, err := service.Unlink(ctx, "decision.database", "ops.maintenance", "")
	if err != nil || !removed {
		t.Fatalf("unlink failed: %v %v", removed, err)
	}
	links, err := service.Links(ctx, "decision.database")
	if err != nil || len(links) != 0 {
		t.Fatalf("links remained after unlink: %#v %v", links, err)
	}
}

func TestIngestDiscoversMaterialsOptionallyAndIncrementally(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	readme := filepath.Join(root, "README.md")
	notes := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(readme, []byte("# Purpose\nProject context for everyone.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("Release checklist and milestones.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := openTestService(t, filepath.Join(t.TempDir(), "context.db"), "demo")

	first, err := service.Ingest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if first.MaterialCount != 2 || first.Processed != 2 || first.Changes.Added != 2 {
		t.Fatalf("unexpected first ingest: %#v", first)
	}
	second, err := service.Ingest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if second.Processed != 0 || second.Changes.Unchanged != 2 || second.EntityCount != first.EntityCount {
		t.Fatalf("unexpected unchanged ingest: %#v", second)
	}
	query, err := service.Query(ctx, "Project context for everyone", 10)
	if err != nil || len(query.Matches) == 0 || !strings.Contains(query.Matches[0].Value, "Project context for everyone") {
		t.Fatalf("ingested document missing from query: %#v, %v", query, err)
	}

	if err := os.WriteFile(readme, []byte("# Intent\nDomain-neutral project context.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(notes); err != nil {
		t.Fatal(err)
	}
	third, err := service.Ingest(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if third.Changes.Modified != 1 || third.Changes.Removed != 1 || third.Processed != 1 {
		t.Fatalf("unexpected changed ingest: %#v", third)
	}
}
