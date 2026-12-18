package app

import (
	"context"
	"errors"
	"fmt"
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

func TestIngestPreservesOtherPathsIsIdempotentAndProtectsIgnoredFiles(t *testing.T) {
	ctx := context.Background()
	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirA, "report.md"), []byte("# Report A\nAlpha revenue growth.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileB := filepath.Join(dirB, "service.go")
	if err := os.WriteFile(fileB, []byte("package svc\nfunc BetaHandler() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ignored := filepath.Join(dirB, ".env")
	if err := os.WriteFile(ignored, []byte("API_KEY=secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := openTestService(t, filepath.Join(t.TempDir(), "context.db"), "demo")

	// Sequential ingest of dirA followed by single fileB keeps both searchable.
	if _, err := service.Ingest(ctx, dirA); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ingest(ctx, fileB); err != nil {
		t.Fatal(err)
	}
	if res, err := service.Query(ctx, "Alpha revenue", 5); err != nil || len(res.Matches) == 0 {
		t.Fatalf("dirA material was wiped by ingesting fileB: %#v %v", res, err)
	}
	if res, err := service.Query(ctx, "BetaHandler", 5); err != nil || len(res.Matches) == 0 {
		t.Fatalf("fileB symbol missing after ingest: %#v %v", res, err)
	}

	// Re-ingesting a single file already inside dirA is idempotent (no duplicate materials).
	reingest, err := service.Ingest(ctx, filepath.Join(dirA, "report.md"))
	if err != nil || reingest.Processed != 0 || reingest.Changes.Unchanged != 1 {
		t.Fatalf("single-file re-ingest was not idempotent: %#v %v", reingest, err)
	}
	stored, err := service.store.Materials(ctx, "demo")
	if err != nil || len(stored) != 2 {
		t.Fatalf("expected exactly 2 materials, got %#v %v", stored, err)
	}

	// Passing an ignored single file returns an error and preserves existing materials.
	if _, err := service.Ingest(ctx, ignored); err == nil {
		t.Fatal("ingesting ignored .env file succeeded")
	}
	stored, err = service.store.Materials(ctx, "demo")
	if err != nil || len(stored) != 2 {
		t.Fatalf("existing materials lost after ignored ingest: %#v %v", stored, err)
	}
}

func TestGetByTopicPathAndNodeIDReturnsMemoryAndLinks(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "context.db"), "demo")

	policy := "Require signed audit logs."
	audit := "Rotate signing keys quarterly."
	if _, err := service.Remember(ctx, "intent.auth.policy", memory.Decision, &policy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Remember(ctx, "ops.audit", memory.Note, &audit, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "intent.auth.policy", "ops.audit", "depends_on"); err != nil {
		t.Fatal(err)
	}

	for _, lookup := range []string{"auth.policy", "intent:intent.auth.policy"} {
		got, err := service.Get(ctx, lookup)
		if err != nil || got.Memory == nil || got.Memory.Key != "intent.auth.policy" || len(got.Links) != 1 || got.Links[0].ToKey != "ops.audit" {
			t.Fatalf("Get(%q) did not return durable Memory and Links: %#v %v", lookup, got, err)
		}
	}
}

func TestQueryRanksAllTermMatchesFirstAndPreservesKoreanSubstringAtLimit20(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "context.db"), "demo")

	// Multi-term query: all-term match must outrank single-word repeated noise.
	noiseVal := "margin margin margin margin overview"
	exactVal := "quarterly operating margin and cashflow discipline"
	if _, err := service.Remember(ctx, "noise.margin", memory.Note, &noiseVal, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Remember(ctx, "thesis.cashflow", memory.Decision, &exactVal, nil); err != nil {
		t.Fatal(err)
	}
	ranked, err := service.Query(ctx, "cashflow margin", 5)
	if err != nil || len(ranked.Matches) < 2 || ranked.Matches[0].Key != "thesis.cashflow" {
		t.Fatalf("all-term match did not rank first: %#v %v", ranked.Matches, err)
	}

	// 22 FTS matches + 1 Korean substring match that FTS unicode61 cannot split.
	for i := 1; i <= 22; i++ {
		val := fmt.Sprintf("투자 분석 노트 %d 현금", i)
		if _, err := service.Remember(ctx, fmt.Sprintf("note.ko-%02d", i), memory.Note, &val, nil); err != nil {
			t.Fatal(err)
		}
	}
	koreanSub := "기업의 잉여현금흐름마진율 추이를 분기마다 점검한다"
	if _, err := service.Remember(ctx, "thesis.korean-sub", memory.Decision, &koreanSub, nil); err != nil {
		t.Fatal(err)
	}

	// Querying a mid-word Korean substring must still find thesis.korean-sub.
	subResult, err := service.Query(ctx, "흐름마진", 5)
	if err != nil || len(subResult.Matches) == 0 || subResult.Matches[0].Key != "thesis.korean-sub" {
		t.Fatalf("Korean substring match dropped: %#v %v", subResult.Matches, err)
	}

	// Requesting limit 20 returns all 20 matches (seed cap scales with limit).
	twenty, err := service.Query(ctx, "투자", 20)
	if err != nil || len(twenty.Matches) != 20 {
		t.Fatalf("limit 20 query returned %d matches, want 20: %v", len(twenty.Matches), err)
	}
}

func TestUnlinkRemovesNeighborFromQueryPPR(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "app-unlink.db"), "demo")
	first := "Primary liquidity rule"
	second := "Secondary completely unrelated term xyzzy"
	if _, err := service.Remember(ctx, "decision.liq", memory.Decision, &first, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Remember(ctx, "note.other", memory.Note, &second, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "decision.liq", "note.other", "depends_on"); err != nil {
		t.Fatal(err)
	}
	linkedQuery, err := service.Query(ctx, "liquidity", 5)
	if err != nil || len(linkedQuery.Matches) != 2 {
		t.Fatalf("expected linked neighbor in query: %#v %v", linkedQuery.Matches, err)
	}
	if removed, err := service.Unlink(ctx, "decision.liq", "note.other", ""); err != nil || !removed {
		t.Fatalf("unlink failed: %v %v", removed, err)
	}
	unlinkedQuery, err := service.Query(ctx, "liquidity", 5)
	if err != nil || len(unlinkedQuery.Matches) != 1 || unlinkedQuery.Matches[0].Key != "decision.liq" {
		t.Fatalf("unlinked neighbor still appeared in query: %#v %v", unlinkedQuery.Matches, err)
	}
}
