package store

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/material"
	"github.com/sehwan505/purpory/internal/memory"
	"github.com/sehwan505/purpory/internal/project"
)

func openConcurrently(t *testing.T, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const count = 40
	start := make(chan struct{})
	results := make(chan error, count)
	for range count {
		go func() {
			<-start
			database, err := Open(ctx, path)
			if err == nil {
				err = database.Close()
			}
			results <- err
		}()
	}
	close(start)
	for range count {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestConcurrentStoreOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "purpory.db")
	t.Run("new", func(t *testing.T) { openConcurrently(t, path) })
	t.Run("initialized", func(t *testing.T) { openConcurrently(t, path) })
}

func openAtMigration(t *testing.T, ctx context.Context, path string, maxExclusive int) *Store {
	t.Helper()
	db, err := openSQLite(path, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	old := &Store{db: db, path: path}
	if err := old.configure(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL DEFAULT (unixepoch())) STRICT"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	for _, entry := range entries {
		version, err := strconv.Atoi(strings.SplitN(entry.Name(), "_", 2)[0])
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		if version >= maxExclusive {
			break
		}
		script, err := migrations.ReadFile("migrations/" + entry.Name())
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err := old.applyMigration(ctx, version, string(script)); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	return old
}

func TestUpgradeFrom026PreservesCanonicalDataAndBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "purpory.db")
	old := openAtMigration(t, ctx, path, 27)
	defer old.Close()

	if _, err := old.db.ExecContext(ctx, `INSERT INTO projects(id, name, root, registered) VALUES ('demo', 'Demo', '/demo', 1)`); err != nil {
		t.Fatal(err)
	}
	value := "Preserve explicit knowledge."
	entry, err := memory.New("demo", "policy.keep", memory.Decision, &value, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `INSERT INTO memories(project_id, key, kind, value, source, content_hash) VALUES (?, ?, ?, ?, ?, ?)`,
		entry.ProjectID, entry.Key, entry.Kind, entry.Value, entry.Source, entry.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `INSERT INTO memory_versions(project_id, key, kind, value, source, content_hash) VALUES (?, ?, ?, ?, ?, ?)`,
		entry.ProjectID, entry.Key, entry.Kind, entry.Value, entry.Source, entry.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `INSERT INTO nodes(project_id, id, label, kind, subkind, ref, owner, state, provenance, content) VALUES ('demo', 'intent:policy.keep', 'policy.keep', 'intent', 'decision', 'policy.keep', 'durable', 'active', 'memory', ?)`, value); err != nil {
		t.Fatal(err)
	}
	if err := old.SaveEmbedding(ctx, "demo", "intent:policy.keep", entry.Hash, "legacy-embed", []float64{1}); err != nil {
		t.Fatal(err)
	}
	for key, val := range map[string]string{"model.gate": "old-gate", "model.reconcile": "old-model", "model.embedding": "legacy-embed"} {
		if err := old.SaveSetting(ctx, key, val); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.SaveCredential(ctx, "provider.openai-codex.oauth", []byte("encrypted-token")); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	openConcurrently(t, path)
	current, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	got, err := current.Memory(ctx, "demo", entry.Key)
	if err != nil || got.Hash != entry.Hash {
		t.Fatalf("memory lost: %#v %v", got, err)
	}
	versions, err := current.MemoryVersions(ctx, "demo", entry.Key)
	if err != nil || len(versions) != 1 {
		t.Fatalf("versions lost: %#v %v", versions, err)
	}
	vectors, err := current.Embeddings(ctx, "demo", "legacy-embed")
	if err != nil || len(vectors) != 1 {
		t.Fatalf("embeddings lost: %#v %v", vectors, err)
	}
	binding, found, err := current.Setting(ctx, "model.embedding")
	if err != nil || !found || binding != `{"provider":"ollama","model":"legacy-embed","dimensions":512}` {
		t.Fatalf("embedding binding not migrated: %q %v", binding, err)
	}
	backups, err := filepath.Glob(path + ".before-027-*.bak")
	if err != nil || len(backups) != 1 {
		t.Fatalf("missing migration backup: %#v %v", backups, err)
	}
	if info, err := os.Stat(backups[0]); err != nil || info.Size() == 0 {
		t.Fatalf("missing backup: %v", err)
	}
}

func TestUpgradeFrom027To028MigratesMemoryLinksRelaxesConstraintAndBuildsFTS(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "purpory027.db")
	old := openAtMigration(t, ctx, path, 28)
	defer old.Close()

	if _, err := old.db.ExecContext(ctx, `INSERT INTO projects(id, name, root, registered) VALUES ('demo', 'Demo', '/demo', 1)`); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		key, kind, nodeKind, val string
	}{
		{"decision.storage", "decision", "intent", "Use SQLite"},
		{"note.backup", "note", "knowledge", "Copy database file regularly"},
	} {
		entry, err := memory.New("demo", item.key, memory.Kind(item.kind), &item.val, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.db.ExecContext(ctx, `INSERT INTO memories(project_id, key, kind, value, source, content_hash) VALUES (?, ?, ?, ?, NULL, ?)`,
			entry.ProjectID, entry.Key, entry.Kind, entry.Value, entry.Hash); err != nil {
			t.Fatal(err)
		}
		if _, err := old.db.ExecContext(ctx, `INSERT INTO nodes(project_id, id, label, kind, subkind, ref, owner, state, provenance, content) VALUES ('demo', ?, ?, ?, ?, ?, 'durable', 'active', 'memory', ?)`,
			graph.ReferenceID(item.nodeKind, item.key), item.key, item.nodeKind, item.kind, item.key, item.val); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := old.db.ExecContext(ctx, `
		INSERT INTO edges(project_id, source_id, target_id, relation, owner, provenance, state, created_at)
		VALUES ('demo', 'intent:decision.storage', 'knowledge:note.backup', 'depends_on', 'durable', 'explicit', 'active', unixepoch())
	`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	openConcurrently(t, path)
	upgraded, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()

	// Existing durable memory-to-memory edge was migrated into memory_links and removed from edges.
	links, err := upgraded.Links(ctx, "demo", "decision.storage")
	if err != nil || len(links) != 1 || links[0].ToKey != "note.backup" || links[0].Relation != "depends_on" {
		t.Fatalf("memory link not migrated: %#v %v", links, err)
	}
	var remainingDurableEdges int
	if err := upgraded.db.QueryRowContext(ctx, `SELECT count(*) FROM edges WHERE project_id = 'demo' AND owner = 'durable' AND state = 'active'`).Scan(&remainingDurableEdges); err != nil || remainingDurableEdges != 0 {
		t.Fatalf("migrated durable edge remained in edges table: %d %v", remainingDurableEdges, err)
	}
	// Deleting the migrated link leaves zero active links or residual edges.
	if deleted, err := upgraded.DeleteLink(ctx, "demo", "decision.storage", "note.backup", ""); err != nil || !deleted {
		t.Fatalf("failed to delete migrated link: %v %v", deleted, err)
	}
	if _, graphEdges, err := upgraded.Graph(ctx, "demo"); err != nil || len(graphEdges) != 0 {
		t.Fatalf("residual edges remained after unlinking migrated edge: %#v %v", graphEdges, err)
	}
	// Existing memory is searchable via FTS5 immediately after migration.
	ids, err := upgraded.SearchFTS(ctx, "demo", "SQLite", 5)
	if err != nil || len(ids) != 1 || ids[0] != "intent:decision.storage" {
		t.Fatalf("FTS backfill failed: %#v %v", ids, err)
	}
	// Relaxed CHECK constraint allows saving both value and source together.
	val, src := "Use SQLite with WAL", "https://sqlite.org/wal.html"
	combined, err := memory.New("demo", "decision.storage", memory.Decision, &val, &src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upgraded.SaveMemory(ctx, combined); err != nil {
		t.Fatalf("combined value+source save failed after 028: %v", err)
	}
	// Project description column works.
	if err := upgraded.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo", Description: "Upgraded project"}); err != nil {
		t.Fatal(err)
	}
	gotProject, err := upgraded.Project(ctx, "demo")
	if err != nil || gotProject.Description != "Upgraded project" {
		t.Fatalf("project description not saved: %#v %v", gotProject, err)
	}
}

func TestUpgradeFrom028To029PreservesExistingMemoriesAsVerifiedAndDefaultsNewToDraft(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "purpory028.db")
	old := openAtMigration(t, ctx, path, 29)
	defer old.Close()

	if _, err := old.db.ExecContext(ctx, `INSERT INTO projects(id, name, root, description, registered) VALUES ('demo', 'Demo', '', 'Legacy', 1)`); err != nil {
		t.Fatal(err)
	}
	val := "Existing durable fact from v028"
	entry, err := memory.New("demo", "legacy.fact", memory.Decision, &val, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `
		INSERT INTO memories(project_id, key, kind, value, source, content_hash)
		VALUES (?, ?, ?, ?, NULL, ?)
	`, entry.ProjectID, entry.Key, entry.Kind, entry.Value, entry.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := old.db.ExecContext(ctx, `
		INSERT INTO memory_versions(project_id, key, kind, value, source, content_hash)
		VALUES (?, ?, ?, ?, NULL, ?)
	`, entry.ProjectID, entry.Key, entry.Kind, entry.Value, entry.Hash); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	openConcurrently(t, path)
	upgraded, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()

	legacy, err := upgraded.Memory(ctx, "demo", "legacy.fact")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Status != memory.StatusVerified || legacy.Pinned || legacy.UpdatedSeq != 0 {
		t.Fatalf("upgraded legacy memory = %#v, want status=verified pinned=false updatedSeq=0", legacy)
	}
	versions, err := upgraded.MemoryVersions(ctx, "demo", "legacy.fact")
	if err != nil || len(versions) != 1 || versions[0].Status != memory.StatusVerified || versions[0].Pinned {
		t.Fatalf("upgraded legacy versions = %#v, %v", versions, err)
	}

	// Brand new memory defaults to draft + unpinned and receives a monotonic updated_seq.
	freshVal := "Brand new draft memory"
	freshEntry, err := memory.New("demo", "fresh.note", memory.Note, &freshVal, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upgraded.SaveMemory(ctx, freshEntry); err != nil {
		t.Fatal(err)
	}
	fresh, err := upgraded.Memory(ctx, "demo", "fresh.note")
	if err != nil || fresh.Status != memory.StatusDraft || fresh.Pinned || fresh.UpdatedSeq <= legacy.UpdatedSeq {
		t.Fatalf("new memory after v029 = %#v, %v", fresh, err)
	}

	// Raw SQL insert without status/pinned honors schema DEFAULT 'draft' and DEFAULT 0.
	if _, err := upgraded.db.ExecContext(ctx, `
		INSERT INTO memories(project_id, key, kind, value, content_hash)
		VALUES ('demo', 'raw.default', 'note', 'raw value', 'deadbeef')
	`); err != nil {
		t.Fatal(err)
	}
	raw, err := upgraded.Memory(ctx, "demo", "raw.default")
	if err != nil || raw.Status != memory.StatusDraft || raw.Pinned {
		t.Fatalf("raw SQL default after v029 = %#v, %v", raw, err)
	}
}

func TestKnowledgePublishRejectsStaleProcess(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "purpory.db")
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	revision, err := second.KnowledgeRevision(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	materials := []material.Material{{ID: "one", URI: "file:one.md", MediaType: "text/markdown", Hash: "one"}}
	if err := first.ReplaceKnowledge(ctx, "demo", materials, nil, nil, nil, revision); err != nil {
		t.Fatal(err)
	}
	if err := second.ReplaceKnowledge(ctx, "demo", nil, nil, nil, nil, revision); err == nil {
		t.Fatal("stale process overwrote a committed snapshot")
	}
	got, err := first.Materials(ctx, "demo")
	if err != nil || len(got) != 1 || got[0].ID != "one" {
		t.Fatalf("snapshot lost: %#v %v", got, err)
	}
}

func TestProjectOrderBreaksTimestampTiesByID(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "purpory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, id := range []string{"b", "a"} {
		if err := database.SaveProject(ctx, project.Project{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.db.ExecContext(ctx, "UPDATE projects SET updated_at = 1, created_at = 1"); err != nil {
		t.Fatal(err)
	}
	projects, err := database.Projects(ctx)
	if err != nil || projects[0].ID != "a" {
		t.Fatalf("project tie: %#v %v", projects, err)
	}
}

func TestManualBatchRejectsStaleHashesWithoutPartialWrites(t *testing.T) {
	ctx := context.Background()
	database, err := Open(ctx, filepath.Join(t.TempDir(), "purpory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.SaveProject(ctx, project.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	old := "before"
	for _, key := range []string{"policy.one", "policy.two"} {
		entry, err := memory.New("demo", key, memory.Note, &old, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.SaveMemory(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	first, err := database.Memory(ctx, "demo", "policy.one")
	if err != nil {
		t.Fatal(err)
	}
	next, stale := "after", "stale"
	changes := []memory.BatchChange{
		{Key: "policy.one", Kind: memory.Note, Value: &next, ExpectedHash: &first.Hash, ExpectedHashSet: true},
		{Key: "policy.two", Kind: memory.Note, Value: &next, ExpectedHash: &stale, ExpectedHashSet: true},
	}
	result, err := database.PreviewMemoryBatch(ctx, "demo", changes, true)
	if err != nil || result.Applied || result.Changes[1].Action != "conflict" {
		t.Fatalf("stale batch accepted: %#v %v", result, err)
	}
	unchanged, err := database.Memory(ctx, "demo", "policy.one")
	if err != nil || unchanged.Hash != first.Hash {
		t.Fatalf("partial batch write: %#v %v", unchanged, err)
	}
	changes[1].ExpectedHash = &first.Hash
	result, err = database.PreviewMemoryBatch(ctx, "demo", changes, true)
	if err != nil || !result.Applied || result.Changes[0].VersionID == 0 || result.Changes[1].VersionID == 0 {
		t.Fatalf("valid batch rejected: %#v %v", result, err)
	}
}
