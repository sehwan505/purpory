package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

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

	// Confirm promotes to verified.
	if ok, err := database.ConfirmMemory(ctx, "demo", "core.rule"); err != nil || !ok {
		t.Fatalf("confirm failed: %v %v", ok, err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.Status != memory.StatusVerified {
		t.Fatalf("confirmed status = %q, want verified", got.Status)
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

	// Editing with --verified keeps verified; pinning without --force succeeds.
	v3 := "Verified rule"
	entry3, _ := memory.New("demo", "core.rule", memory.Decision, &v3, nil)
	if _, err := database.SaveMemoryWithOptions(ctx, entry3, SaveOptions{StatusSet: true, Status: memory.StatusVerified}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{PinSet: true, Pinned: true}); err != nil {
		t.Fatal(err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if !got.Pinned || got.Status != memory.StatusVerified {
		t.Fatalf("pin/verified state unexpected: %#v", got)
	}

	// Confirming a pinned memory succeeds without --force.
	if ok, err := database.ConfirmMemory(ctx, "demo", "core.rule"); err != nil || !ok {
		t.Fatalf("confirm on pinned memory failed: %v %v", ok, err)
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
	if _, err := database.SaveMemoryWithOptions(ctx, entry3, SaveOptions{StatusSet: true, Status: memory.StatusDraft}); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("draft downgrade via same-content save without force = %v, want ErrPinned", err)
	}
	if _, err := database.DeleteMemory(ctx, "demo", "core.rule"); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("delete pinned without force = %v, want ErrPinned", err)
	}

	// Forced draft downgrade succeeds, and non-destructive confirm promotes back without --force.
	if _, err := database.UpdateMemoryMetadata(ctx, "demo", "core.rule", SaveOptions{StatusSet: true, Status: memory.StatusDraft, Force: true}); err != nil {
		t.Fatalf("forced draft downgrade failed: %v", err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.Status != memory.StatusDraft || !got.Pinned {
		t.Fatalf("state after forced draft downgrade unexpected: %#v", got)
	}
	if ok, err := database.ConfirmMemory(ctx, "demo", "core.rule"); err != nil || !ok {
		t.Fatalf("re-confirm after draft downgrade failed: %v %v", ok, err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if got.Status != memory.StatusVerified || !got.Pinned {
		t.Fatalf("state after re-confirm unexpected: %#v", got)
	}

	// Batch --apply touching a pinned memory fails atomically without --force.
	otherVal := "Other note"
	otherEntry, _ := memory.New("demo", "other.note", memory.Note, &otherVal, nil)
	if _, err := database.SaveMemory(ctx, otherEntry); err != nil {
		t.Fatal(err)
	}
	otherStored, _ := database.Memory(ctx, "demo", "other.note")
	otherNext := "Other updated"
	batch := []memory.BatchChange{
		{Key: "other.note", Kind: memory.Note, Value: &otherNext, ExpectedHash: &otherStored.Hash, ExpectedHashSet: true},
		{Key: "core.rule", Kind: memory.Decision, Value: &v4, ExpectedHash: &got.Hash, ExpectedHashSet: true},
	}
	if _, err := database.PreviewMemoryBatchWithForce(ctx, "demo", batch, true, false); !errors.Is(err, memory.ErrPinned) {
		t.Fatalf("batch apply on pinned without force = %v, want ErrPinned", err)
	}
	// Ensure zero partial writes on other.note.
	checkOther, _ := database.Memory(ctx, "demo", "other.note")
	if *checkOther.Value != otherVal {
		t.Fatalf("partial batch write occurred: %#v", checkOther)
	}

	// Batch --apply WITH --force succeeds and preserves pin on core.rule.
	applied, err := database.PreviewMemoryBatchWithForce(ctx, "demo", batch, true, true)
	if err != nil || !applied.Applied {
		t.Fatalf("batch apply with force failed: %#v %v", applied, err)
	}
	got, _ = database.Memory(ctx, "demo", "core.rule")
	if !got.Pinned || *got.Value != v4 || got.Status != memory.StatusDraft {
		t.Fatalf("forced batch update state unexpected: %#v", got)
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

func TestBatchPreviewAndApplyAlignStatusAndTrimWhitespace(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "batch-status.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}

	val := "Stable value"
	entry, _ := memory.New("demo", "status.item", memory.Note, &val, nil)
	if _, err := database.SaveMemory(ctx, entry); err != nil {
		t.Fatal(err)
	}
	stored, _ := database.Memory(ctx, "demo", "status.item")

	// Status-only change (draft -> " verified ") must preview as "updated" and apply as "updated".
	promote := []memory.BatchChange{{
		Key:             "status.item",
		Kind:            memory.Note,
		Value:           &val,
		Status:          " verified ",
		ExpectedHash:    &stored.Hash,
		ExpectedHashSet: true,
	}}
	preview, err := database.PreviewMemoryBatch(ctx, "demo", promote, false)
	if err != nil || preview.Changes[0].Action != "updated" {
		t.Fatalf("status-only batch preview = %#v, %v; want action=updated", preview, err)
	}
	applied, err := database.PreviewMemoryBatch(ctx, "demo", promote, true)
	if err != nil || !applied.Applied || applied.Changes[0].Action != "updated" {
		t.Fatalf("status-only batch apply = %#v, %v; want action=updated", applied, err)
	}
	stored, _ = database.Memory(ctx, "demo", "status.item")
	if stored.Status != memory.StatusVerified {
		t.Fatalf("status after batch promote = %q, want verified", stored.Status)
	}

	// Whitespace-only status must be treated as unset: unchanged in preview and apply, keeping verified.
	whitespaceStatus := []memory.BatchChange{{
		Key:             "status.item",
		Kind:            memory.Note,
		Value:           &val,
		Status:          "   ",
		ExpectedHash:    &stored.Hash,
		ExpectedHashSet: true,
	}}
	previewWS, err := database.PreviewMemoryBatch(ctx, "demo", whitespaceStatus, false)
	if err != nil || previewWS.Changes[0].Action != "unchanged" {
		t.Fatalf("whitespace status preview = %#v, %v; want unchanged", previewWS, err)
	}
	appliedWS, err := database.PreviewMemoryBatch(ctx, "demo", whitespaceStatus, true)
	if err != nil || !appliedWS.Applied || appliedWS.Changes[0].Action != "unchanged" {
		t.Fatalf("whitespace status apply = %#v, %v; want unchanged", appliedWS, err)
	}
	stored, _ = database.Memory(ctx, "demo", "status.item")
	if stored.Status != memory.StatusVerified {
		t.Fatalf("whitespace status unexpectedly downgraded verified memory: %#v", stored)
	}
}
