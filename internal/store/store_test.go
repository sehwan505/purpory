package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/material"
	"github.com/sehwan505/purpory/internal/memory"
	"github.com/sehwan505/purpory/internal/project"
)

func TestOpenReadOnly(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "database with space.db")
	database, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	want := project.Project{ID: "demo", Name: "Demo", Description: "Core notes"}
	if err := database.SaveProject(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	database, err = OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if got, err := database.Project(ctx, want.ID); err != nil || got != want {
		t.Fatalf("read-only project = %#v, %v", got, err)
	}
	if database.db.Stats().MaxOpenConnections != 1 {
		t.Fatalf("read-only connection limit = %d", database.db.Stats().MaxOpenConnections)
	}
	if err := database.SaveProject(ctx, project.Project{ID: "other", Name: "Other"}); err == nil {
		t.Fatal("read-only store accepted a write")
	}

	missing := filepath.Join(t.TempDir(), "missing.db")
	if value, err := OpenReadOnly(ctx, missing); err == nil {
		value.Close()
		t.Fatal("read-only store created a missing database")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing database was created: %v", err)
	}
}

func TestMaintainRemovesOnlyOrphanEmbeddingsAndPrunesHistory(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	current := project.Project{ID: "demo", Name: "Demo"}
	if err := database.SaveProject(ctx, current); err != nil {
		t.Fatal(err)
	}
	value := "Keep this memory."
	entry, err := memory.New(current.ID, "intent.keep", memory.Decision, &value, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SaveMemory(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveEmbedding(ctx, current.ID, graph.ReferenceID(graph.KindIntent, entry.Key), entry.Hash, "test", []float64{1}); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveEmbedding(ctx, current.ID, "knowledge:gone", "gone", "test", []float64{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.db.ExecContext(ctx, `INSERT INTO search_fts(project_id, node_id, label, source, content) VALUES (?, 'knowledge:gone', 'gone', '', 'orphan fts text')`, current.ID); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 105; index++ {
		updated := fmt.Sprintf("Keep this memory, revision %d.", index+1)
		version, err := memory.New(current.ID, entry.Key, memory.Decision, &updated, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.SaveMemory(ctx, version); err != nil {
			t.Fatal(err)
		}
	}

	const historyLimit = 100
	result, err := database.Maintain(ctx, historyLimit)
	if err != nil || result.OrphanEmbeddings != 1 || result.OrphanFTSEntries != 1 || result.PrunedMemoryVersions != 6 || result.BytesBefore <= 0 || result.BytesAfter <= 0 {
		t.Fatalf("maintenance = %#v, %v", result, err)
	}
	if ids, err := database.SearchFTS(ctx, current.ID, "orphan", 5); err != nil || len(ids) != 0 {
		t.Fatalf("orphan FTS entry survived maintenance: %#v %v", ids, err)
	}
	if ids, err := database.SearchFTS(ctx, current.ID, "Keep this memory", 5); err != nil || len(ids) != 1 {
		t.Fatalf("live FTS entry was lost during maintenance: %#v %v", ids, err)
	}
	embeddings, err := database.Embeddings(ctx, current.ID, "test")
	if err != nil || len(embeddings) != 1 || embeddings[0].NodeID != graph.ReferenceID(graph.KindIntent, entry.Key) {
		t.Fatalf("embeddings after maintenance = %#v, %v", embeddings, err)
	}
	versions, err := database.MemoryVersions(ctx, current.ID, entry.Key)
	if err != nil || len(versions) != historyLimit || versions[0].Value == nil || *versions[0].Value != "Keep this memory, revision 105." || versions[len(versions)-1].Value == nil || *versions[len(versions)-1].Value != value {
		t.Fatalf("versions after maintenance = %d, %v", len(versions), err)
	}
}

func TestProjectRoundTripAndResolution(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	if _, err := database.ResolveProject(ctx, ""); !errors.Is(err, project.ErrNotRegistered) {
		t.Fatalf("empty resolve = %v, want ErrNotRegistered", err)
	}

	first := project.Project{ID: "demo", Name: "Purpory", Description: "Personal notes"}
	if err := database.SaveProject(ctx, first); err != nil {
		t.Fatal(err)
	}
	got, err := database.Project(ctx, first.ID)
	if err != nil || got != first {
		t.Fatalf("project mismatch: got %#v, want %#v, err=%v", got, first, err)
	}
	// Single registered project resolves automatically.
	if resolved, err := database.ResolveProject(ctx, ""); err != nil || resolved != first {
		t.Fatalf("single project resolve = %#v, %v", resolved, err)
	}

	second := project.Project{ID: "work", Name: "Work"}
	if err := database.SaveProject(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err := database.ResolveProject(ctx, ""); !errors.Is(err, project.ErrAmbiguous) {
		t.Fatalf("ambiguous resolve = %v, want ErrAmbiguous", err)
	}
	if _, err := database.SetDefaultProject(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if resolved, err := database.ResolveProject(ctx, ""); err != nil || resolved != second {
		t.Fatalf("default project resolve = %#v, %v", resolved, err)
	}
	if resolved, err := database.ResolveProject(ctx, first.ID); err != nil || resolved != first {
		t.Fatalf("explicit project override = %#v, %v", resolved, err)
	}

	removed, err := database.RemoveProject(ctx, second.ID)
	if err != nil || !removed {
		t.Fatalf("remove project = %v, %v", removed, err)
	}
	if _, err := database.Project(ctx, second.ID); err == nil {
		t.Fatal("removed project remained registered")
	}
	// Removing default clears default.project and falls back to the single remaining project.
	if resolved, err := database.ResolveProject(ctx, ""); err != nil || resolved != first {
		t.Fatalf("fallback resolve after removing default = %#v, %v", resolved, err)
	}
}

func TestProjectsOrdersMostRecentFirst(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	for _, value := range []project.Project{{ID: "old", Name: "Old"}, {ID: "new", Name: "New"}} {
		if err := database.SaveProject(ctx, value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.db.ExecContext(ctx, "UPDATE projects SET updated_at = CASE id WHEN 'old' THEN 1 ELSE 2 END"); err != nil {
		t.Fatal(err)
	}
	values, err := database.Projects(ctx)
	if err != nil || len(values) != 2 || values[0].ID != "new" {
		t.Fatalf("unexpected projects: %#v, %v", values, err)
	}
}

func TestMemoryRoundTripCombinedValueSourceLinksAndFTS(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}

	content := "Use SQLite for local durable memory"
	source := "docs/architecture.md#storage"
	first, err := memory.New("demo", "decision.database", memory.Decision, &content, &source)
	if err != nil {
		t.Fatal(err)
	}
	created, err := database.SaveMemory(ctx, first)
	if err != nil || created.Action != "created" || created.VersionID == 0 {
		t.Fatalf("unexpected create result: %#v %v", created, err)
	}
	unchanged, err := database.SaveMemory(ctx, first)
	if err != nil || unchanged.Action != "unchanged" {
		t.Fatalf("unexpected unchanged result: %#v %v", unchanged, err)
	}
	got, err := database.Memory(ctx, "demo", first.Key)
	if err != nil || got.Value == nil || *got.Value != content || got.Source == nil || *got.Source != source {
		t.Fatalf("memory mismatch: %#v %v", got, err)
	}
	ids, err := database.SearchFTS(ctx, "demo", "SQLite durable", 10)
	if err != nil || len(ids) != 1 || ids[0] != graph.ReferenceID(graph.KindIntent, first.Key) {
		t.Fatalf("FTS search failed: %#v %v", ids, err)
	}

	noteVal := "Run vacuum during weekly maintenance"
	second, err := memory.New("demo", "ops.maintenance", memory.Note, &noteVal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SaveMemory(ctx, second); err != nil {
		t.Fatal(err)
	}
	link, err := database.SaveLink(ctx, "demo", first.Key, second.Key, "supports")
	if err != nil || link.FromKey != first.Key || link.ToKey != second.Key || link.Relation != "supports" {
		t.Fatalf("save link failed: %#v %v", link, err)
	}
	links, err := database.Links(ctx, "demo", first.Key)
	if err != nil || len(links) != 1 || links[0].Relation != "supports" {
		t.Fatalf("list links failed: %#v %v", links, err)
	}
	if deleted, err := database.DeleteMemory(ctx, "demo", first.Key); err != nil || !deleted {
		t.Fatalf("delete memory = %v, %v", deleted, err)
	}
	links, err = database.Links(ctx, "demo", "")
	if err != nil || len(links) != 0 {
		t.Fatalf("links not cleaned on memory delete: %#v %v", links, err)
	}
	ids, err = database.SearchFTS(ctx, "demo", "SQLite", 10)
	if err != nil || len(ids) != 0 {
		t.Fatalf("deleted memory remained in FTS: %#v %v", ids, err)
	}
}

func TestKnowledgeRoundTripAndFTSSync(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	current := project.Project{ID: "demo", Name: "Demo"}
	if err := database.SaveProject(ctx, current); err != nil {
		t.Fatal(err)
	}
	materials := []material.Material{{ID: "readme", URI: "file:README.md", MediaType: "text/markdown", Hash: "abc", Size: 10}}
	materialNodeID := graph.ReferenceID(graph.KindMaterial, materials[0].URI)
	sectionNodeID := graph.ReferenceID(graph.KindKnowledge, "section")
	nodes := []graph.Node{
		{ID: materialNodeID, Label: "README.md", Kind: graph.KindMaterial, Ref: materials[0].URI, MaterialID: "readme", MaterialURI: materials[0].URI},
		{ID: sectionNodeID, Label: "Purpose", Kind: graph.KindKnowledge, Subkind: "section", Ref: "section", MaterialID: "readme", MaterialURI: materials[0].URI, Locator: "line:3", Content: "Project context guide"},
	}
	claims := []graph.Claim{{MaterialID: "readme", SourceID: materialNodeID, TargetID: sectionNodeID, Relation: "contains"}}
	edges := []graph.Edge{{SourceID: materialNodeID, TargetID: sectionNodeID, Relation: "contains"}}
	if err := database.ReplaceKnowledge(ctx, current.ID, materials, nodes, claims, edges, 0); err != nil {
		t.Fatal(err)
	}
	gotMaterials, err := database.Materials(ctx, current.ID)
	if err != nil || len(gotMaterials) != 1 || gotMaterials[0].URI != materials[0].URI {
		t.Fatalf("materials mismatch: %#v, %v", gotMaterials, err)
	}
	gotNodes, gotClaims, err := database.Knowledge(ctx, current.ID)
	if err != nil || len(gotNodes) != 2 || len(gotClaims) != 1 || gotNodes[1].MaterialID != "readme" {
		t.Fatalf("knowledge mismatch: %#v, %#v, %v", gotNodes, gotClaims, err)
	}
	ids, err := database.SearchFTS(ctx, current.ID, "Project context guide", 10)
	if err != nil || len(ids) != 1 || ids[0] != sectionNodeID {
		t.Fatalf("ingested FTS search failed: %#v %v", ids, err)
	}
}

func TestSearchFTSPrioritizesAllTermsBeforeORFallback(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "context.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	for key, val := range map[string]string{
		"noise.one":  "margin margin margin margin report",
		"noise.two":  "margin trend summary",
		"exact.both": "free cash margin conversion",
	} {
		val := val
		entry, err := memory.New("demo", key, memory.Note, &val, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.SaveMemory(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := database.SearchFTS(ctx, "demo", "cash margin", 5)
	if err != nil || len(ids) != 3 || ids[0] != graph.ReferenceID(graph.KindKnowledge, "exact.both") {
		t.Fatalf("AND match did not rank first: %#v %v", ids, err)
	}
}

func TestPinProtectionAndTrustStatusTransitions(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "trust.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}

	v1 := "Initial hypothesis"
	entry, err := memory.New("demo", "core.rule", memory.Decision, &v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SaveMemory(ctx, entry); err != nil {
		t.Fatal(err)
	}
	got, err := database.Memory(ctx, "demo", "core.rule")
	if err != nil || got.Status != memory.StatusDraft || got.Pinned {
		t.Fatalf("new memory should default to draft/unpinned: %#v %v", got, err)
	}

	// Standalone --verified promotes to verified and refreshes updated_at.
	if res, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{StatusSet: true, Status: memory.StatusVerified}); err != nil || res.Action != "updated" {
		t.Fatalf("promote to verified failed: %#v %v", res, err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.Status != memory.StatusVerified {
		t.Fatalf("verified status = %q, want verified", got.Status)
	}

	// Editing a verified memory without --verified transitions back to draft.
	v2 := "Revised hypothesis"
	entry2, _ := memory.New("demo", "core.rule", memory.Decision, &v2, nil)
	if _, err := database.SaveMemory(ctx, entry2); err != nil {
		t.Fatal(err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.Status != memory.StatusDraft {
		t.Fatalf("edited verified memory without --verified = %q, want draft", got.Status)
	}

	// Pinning a draft memory and then promoting with standalone --verified succeeds without --force.
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{PinSet: true, Pinned: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.db.ExecContext(ctx, "UPDATE memories SET updated_at = 1 WHERE project_id = ? AND key = ?", "demo", "core.rule"); err != nil {
		t.Fatal(err)
	}
	if res, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{StatusSet: true, Status: memory.StatusVerified}); err != nil || res.Action != "updated" {
		t.Fatalf("promote pinned memory to verified without force failed: %#v %v", res, err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if !got.Pinned || got.Status != memory.StatusVerified || got.UpdatedAt == "1970-01-01T00:00:01Z" {
		t.Fatalf("pin/verified state or timestamp refresh unexpected: %#v", got)
	}

	// Re-verifying an already verified pinned memory refreshes updated_at without --force.
	if _, err := database.db.ExecContext(ctx, "UPDATE memories SET updated_at = 1 WHERE project_id = ? AND key = ?", "demo", "core.rule"); err != nil {
		t.Fatal(err)
	}
	if res, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{StatusSet: true, Status: memory.StatusVerified}); err != nil || res.Action != "updated" {
		t.Fatalf("re-verify on pinned memory failed: %#v %v", res, err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.UpdatedAt == "1970-01-01T00:00:01Z" {
		t.Fatalf("re-verify did not refresh updated_at: %#v", got)
	}

	// Overwrite, unpin, draft downgrade, and delete are all rejected without --force.
	v4 := "Unauthorized overwrite"
	entry4, _ := memory.New("demo", "core.rule", memory.Decision, &v4, nil)
	if _, err := database.SaveMemory(ctx, entry4); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("pinned overwrite without force = %v, want ErrPinned", err)
	}
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{PinSet: true, Pinned: false}); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("unpin without force = %v, want ErrPinned", err)
	}
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{StatusSet: true, Status: memory.StatusDraft}); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("draft downgrade via metadata without force = %v, want ErrPinned", err)
	}
	if _, err := database.SaveMemoryWithOptions(ctx, entry2, SaveOptions{StatusSet: true, Status: memory.StatusDraft}); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("draft downgrade via same-content save without force = %v, want ErrPinned", err)
	}
	if _, err := database.DeleteMemory(ctx, "demo", "core.rule"); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("delete pinned without force = %v, want ErrPinned", err)
	}

	// Forced overwrite preserves pin and resets status to draft unless --verified is set.
	if _, err := database.SaveMemoryWithOptions(ctx, entry4, SaveOptions{Force: true}); err != nil {
		t.Fatalf("forced overwrite failed: %v", err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if !got.Pinned || *got.Value != v4 || got.Status != memory.StatusDraft {
		t.Fatalf("forced overwrite state unexpected: %#v", got)
	}

	// Forced unpin and forced delete succeed.
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{PinSet: true, Pinned: false, Force: true}); err != nil {
		t.Fatalf("forced unpin failed: %v", err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.Pinned {
		t.Fatal("memory remained pinned after forced unpin")
	}
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{PinSet: true, Pinned: true}); err != nil {
		t.Fatal(err)
	}
	if deleted, err := database.DeleteMemoryWithForce(ctx, "demo", "core.rule", true); err != nil || !deleted {
		t.Fatalf("forced delete failed: %v %v", deleted, err)
	}
}

func TestConcurrentWritesAcrossConnectionsSucceedWithoutSQLiteBusy(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")

	setup, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := setup.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	anchorVal := "Shared anchor memory for concurrent link writes."
	anchor, err := memory.New("demo", "anchor.root", memory.Decision, &anchorVal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setup.SaveMemory(ctx, anchor); err != nil {
		t.Fatal(err)
	}
	if err := setup.Close(); err != nil {
		t.Fatal(err)
	}

	const workers = 24
	stores := make([]*Store, workers)
	for i := 0; i < workers; i++ {
		s, err := Open(ctx, dbPath)
		if err != nil {
			t.Fatalf("open worker store %d: %v", i, err)
		}
		stores[i] = s
		t.Cleanup(func() { _ = s.Close() })
	}

	start := make(chan struct{})
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int, s *Store) {
			defer wg.Done()
			<-start

			key := fmt.Sprintf("concurrent.item-%02d", id)
			val := fmt.Sprintf("Concurrent memory payload %d", id)
			entry, err := memory.New("demo", key, memory.Note, &val, nil)
			if err != nil {
				errCh <- fmt.Errorf("worker %d new memory: %w", id, err)
				return
			}
			if _, err := s.SaveMemoryWithOptions(ctx, entry, SaveOptions{}); err != nil {
				errCh <- fmt.Errorf("worker %d save memory: %w", id, err)
				return
			}
			if _, err := s.UpdateMemoryMetadata(ctx, "demo", key, SaveOptions{
				StatusSet: true,
				Status:    memory.StatusVerified,
			}); err != nil {
				errCh <- fmt.Errorf("worker %d update metadata: %w", id, err)
				return
			}
			if _, err := s.SaveLink(ctx, "demo", key, "anchor.root", "supports"); err != nil {
				errCh <- fmt.Errorf("worker %d save link: %w", id, err)
				return
			}

			tempKey := fmt.Sprintf("concurrent.temp-%02d", id)
			tempVal := fmt.Sprintf("Temporary memory %d", id)
			tempEntry, err := memory.New("demo", tempKey, memory.Note, &tempVal, nil)
			if err != nil {
				errCh <- fmt.Errorf("worker %d new temp: %w", id, err)
				return
			}
			if _, err := s.SaveMemoryWithOptions(ctx, tempEntry, SaveOptions{}); err != nil {
				errCh <- fmt.Errorf("worker %d save temp: %w", id, err)
				return
			}
			if deleted, err := s.DeleteMemoryWithForce(ctx, "demo", tempKey, false); err != nil || !deleted {
				errCh <- fmt.Errorf("worker %d delete temp: deleted=%v err=%w", id, deleted, err)
				return
			}
		}(i, stores[i])
	}
	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Error(err)
	}
	if t.Failed() {
		return
	}

	verify, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer verify.Close()
	memories, err := verify.Memories(ctx, "demo", "concurrent")
	if err != nil || len(memories) != workers {
		t.Fatalf("expected %d persisted memories, got %d (err=%v)", workers, len(memories), err)
	}
	for _, item := range memories {
		if item.Status != memory.StatusVerified {
			t.Fatalf("memory %q status = %q, want verified", item.Key, item.Status)
		}
	}
	links, err := verify.Links(ctx, "demo", "anchor.root")
	if err != nil || len(links) != workers {
		t.Fatalf("expected %d persisted links, got %d (err=%v)", workers, len(links), err)
	}
}

func TestOpenReadFastPathSucceedsWhileWriterHoldsImmediateLock(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "fastpath.db")

	writer, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := writer.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	v1 := "First durable memory"
	v2 := "Second durable memory"
	m1, err := memory.New("demo", "alpha.one", memory.Decision, &v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := memory.New("demo", "alpha.two", memory.Note, &v2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.SaveMemory(ctx, m1); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.SaveMemory(ctx, m2); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.SaveLink(ctx, "demo", "alpha.one", "alpha.two", "supports"); err != nil {
		t.Fatal(err)
	}

	// Hold an active BEGIN IMMEDIATE write lock on a separate connection.
	lockConn, err := writer.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockConn.Close()
	if _, err := lockConn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer lockConn.ExecContext(context.Background(), "ROLLBACK")
	if _, err := lockConn.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES ('lock.holder', 'active')"); err != nil {
		t.Fatal(err)
	}

	// Opening and reading must bypass write DDL and finish well below busy_timeout.
	readCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()
	reader, err := Open(readCtx, dbPath)
	if err != nil {
		t.Fatalf("store.Open blocked on active BEGIN IMMEDIATE lock: %v", err)
	}
	defer reader.Close()

	memories, err := reader.Memories(readCtx, "demo", "")
	if err != nil || len(memories) != 2 {
		t.Fatalf("Memories under active write lock = %d, %v", len(memories), err)
	}
	got, err := reader.Memory(readCtx, "demo", "alpha.one")
	if err != nil || got.Key != "alpha.one" {
		t.Fatalf("Memory under active write lock = %#v, %v", got, err)
	}
	links, err := reader.Links(readCtx, "demo", "alpha.one")
	if err != nil || len(links) != 1 {
		t.Fatalf("Links under active write lock = %#v, %v", links, err)
	}
}

func TestResolveProjectErrorsWhenDefaultProjectIsMissingOrUnregistered(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "dangling-default.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	sole := project.Project{ID: "sole", Name: "Sole Project"}
	if err := database.SaveProject(ctx, sole); err != nil {
		t.Fatal(err)
	}
	// Point default.project to a non-existent project ID directly in settings.
	if err := database.SaveSetting(ctx, defaultProjectSetting, "ghost-project"); err != nil {
		t.Fatal(err)
	}
	if got, err := database.ResolveProject(ctx, ""); !errors.Is(err, project.ErrNotRegistered) {
		t.Fatalf("dangling default.project silently resolved to %#v (err=%v), want ErrNotRegistered", got, err)
	}

	// Also verify a soft-unregistered project pointed to by default.project returns an error instead of falling back.
	ghost := project.Project{ID: "stale", Name: "Stale"}
	if err := database.SaveProject(ctx, ghost); err != nil {
		t.Fatal(err)
	}
	if _, err := database.SetDefaultProject(ctx, ghost.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := database.db.ExecContext(ctx, "UPDATE projects SET registered = 0 WHERE id = ?", ghost.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := database.ResolveProject(ctx, ""); !errors.Is(err, project.ErrNotRegistered) {
		t.Fatalf("unregistered default.project silently resolved to %#v (err=%v), want ErrNotRegistered", got, err)
	}
}

func TestPreserveKindDeleteVersionsFilterAndAtomicBatch(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "wave3-store.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	// Empty project list returns non-nil empty slice.
	emptyProjects, err := database.Projects(ctx)
	if err != nil || emptyProjects == nil || len(emptyProjects) != 0 {
		t.Fatalf("empty projects should be non-nil empty slice: %#v %v", emptyProjects, err)
	}

	if err := database.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}

	// Empty memories and versions return non-nil empty slices.
	if emptyMems, err := database.Memories(ctx, "demo", ""); err != nil || emptyMems == nil || len(emptyMems) != 0 {
		t.Fatalf("empty memories should be non-nil empty slice: %#v %v", emptyMems, err)
	}
	if emptyVers, err := database.MemoryVersions(ctx, "demo", "missing.key"); err != nil || emptyVers == nil || len(emptyVers) != 0 {
		t.Fatalf("empty versions should be non-nil empty slice: %#v %v", emptyVers, err)
	}

	// 1. PreserveKind keeps decision kind and intent node/embedding identity.
	v1 := "Initial thesis"
	dec, err := memory.New("demo", "thesis.keep", memory.Decision, &v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SaveMemoryWithOptions(ctx, dec, SaveOptions{StatusSet: true, Status: memory.StatusVerified}); err != nil {
		t.Fatal(err)
	}
	intentID := graph.ReferenceID(graph.KindIntent, "thesis.keep")
	if err := database.SaveEmbedding(ctx, "demo", intentID, "h1", "test-model", []float64{1, 0}); err != nil {
		t.Fatal(err)
	}

	// Same value with PreserveKind=true is unchanged and keeps verified status + decision kind.
	samePlaceholder, err := memory.New("demo", "thesis.keep", memory.Note, &v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	sameRes, err := database.SaveMemoryWithOptions(ctx, samePlaceholder, SaveOptions{PreserveKind: true})
	if err != nil || sameRes.Action != "unchanged" || sameRes.Kind != memory.Decision {
		t.Fatalf("same-value preserve kind failed: %#v %v", sameRes, err)
	}

	// New value with PreserveKind=true preserves decision kind and keeps intent node/embedding.
	v2 := "Revised thesis"
	updPlaceholder, err := memory.New("demo", "thesis.keep", memory.Note, &v2, nil)
	if err != nil {
		t.Fatal(err)
	}
	updRes, err := database.SaveMemoryWithOptions(ctx, updPlaceholder, SaveOptions{PreserveKind: true})
	if err != nil || updRes.Action != "updated" || updRes.Kind != memory.Decision {
		t.Fatalf("update preserve kind failed: %#v %v", updRes, err)
	}
	got, err := database.Memory(ctx, "demo", "thesis.keep")
	if err != nil || got.Kind != memory.Decision || *got.Value != v2 {
		t.Fatalf("stored memory lost decision kind: %#v %v", got, err)
	}
	embeds, err := database.Embeddings(ctx, "demo", "test-model")
	if err != nil || len(embeds) != 1 || embeds[0].NodeID != intentID {
		t.Fatalf("intent embedding was dropped on kind-preserved update: %#v %v", embeds, err)
	}

	// 2. DeleteMemory clears memory_versions so key reuse has clean history.
	if deleted, err := database.DeleteMemory(ctx, "demo", "thesis.keep"); err != nil || !deleted {
		t.Fatalf("delete failed: %v %v", deleted, err)
	}
	if vers, err := database.MemoryVersions(ctx, "demo", "thesis.keep"); err != nil || vers == nil || len(vers) != 0 {
		t.Fatalf("versions survived delete: %#v %v", vers, err)
	}
	v3 := "Brand new thesis after reuse"
	recreated, err := memory.New("demo", "thesis.keep", memory.Decision, &v3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SaveMemory(ctx, recreated); err != nil {
		t.Fatal(err)
	}
	reusedVers, err := database.MemoryVersions(ctx, "demo", "thesis.keep")
	if err != nil || len(reusedVers) != 1 || *reusedVers[0].Value != v3 {
		t.Fatalf("reused key history polluted: %#v %v", reusedVers, err)
	}

	// 3. Atomic batch: memories + links in single tx, rollback on pinned violation.
	trueVal, falseVal := true, false
	aVal, bVal, cVal := "Exp A", "Exp B", "Pinned core rule"
	batchRes, affected, err := database.SaveBatch(ctx, "demo", []BatchOperation{
		{Key: "exp.a", Kind: memory.Decision, Value: &aVal, Verified: &trueVal, Pin: &trueVal},
		{Op: "remember", Key: "exp.b", Value: &bVal, Verified: &falseVal, Pin: &falseVal},
		{Op: "link", FromKey: "exp.a", ToKey: "exp.b", Relation: "depends_on"},
	}, false)
	if err != nil || !batchRes.Persisted || batchRes.Applied != 3 || batchRes.Memories != 2 || batchRes.Links != 1 || len(affected) != 2 {
		t.Fatalf("atomic batch failed: %#v affected=%v err=%v", batchRes, affected, err)
	}
	// Batch touching pinned key without force must roll back earlier writes too.
	if _, _, err := database.SaveBatch(ctx, "demo", []BatchOperation{
		{Key: "exp.rollback", Value: &cVal},
		{Key: "exp.a", Value: &cVal},
	}, false); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("expected ErrPinned on pinned batch item, got %v", err)
	}
	if _, err := database.Memory(ctx, "demo", "exp.rollback"); err == nil {
		t.Fatal("earlier op in failed batch was not rolled back")
	}
	// With force=true, modifying pinned key without kind preserves decision kind.
	if _, _, err := database.SaveBatch(ctx, "demo", []BatchOperation{
		{Key: "exp.a", Value: &cVal, Verified: &trueVal},
	}, true); err != nil {
		t.Fatalf("forced batch update failed: %v", err)
	}
	expA, err := database.Memory(ctx, "demo", "exp.a")
	if err != nil || expA.Kind != memory.Decision || *expA.Value != cVal || !expA.Pinned || expA.Status != memory.StatusVerified {
		t.Fatalf("forced batch did not preserve kind/pin: %#v %v", expA, err)
	}

	// 4. MemoriesFiltered supports status, kind, pinned, prefix, and limit.
	filtered, err := database.MemoriesFiltered(ctx, "demo", MemoryFilter{
		Prefix:     "exp",
		Status:     memory.StatusVerified,
		Kind:       memory.Decision,
		PinnedOnly: true,
		Limit:      1,
	})
	if err != nil || len(filtered) != 1 || filtered[0].Key != "exp.a" {
		t.Fatalf("MemoriesFiltered mismatch: %#v %v", filtered, err)
	}
}
