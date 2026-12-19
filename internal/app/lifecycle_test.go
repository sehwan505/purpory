package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sehwan505/purpory/internal/memory"
)

func TestMemoryLifecycle(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")

	value := "Deploy from the release workflow."
	created, err := service.Remember(ctx, "knowledge.deploy", memory.Note, &value, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "knowledge.deploy", "", nil, nil, RememberOptions{Pin: true}); err != nil {
		t.Fatalf("memory was not pinned: %v", err)
	}
	if promoted, err := service.RememberWithOptions(ctx, "knowledge.deploy", "", nil, nil, RememberOptions{Verified: true}); err != nil || promoted.Action != "updated" {
		t.Fatalf("pinned memory was not promoted to verified without force: %#v %v", promoted, err)
	}

	changed := "Deploy only from tagged releases."
	updated, err := service.RememberWithOptions(ctx, "knowledge.deploy", memory.Note, &changed, nil, RememberOptions{Force: true})
	if err != nil || updated.VersionID <= created.VersionID {
		t.Fatalf("memory was not updated: %#v %v", updated, err)
	}
	current, err := service.store.Memory(ctx, "demo", "knowledge.deploy")
	if err != nil || current.Status != memory.StatusDraft || !current.Pinned {
		t.Fatalf("unexpected memory state after unverified update: %#v %v", current, err)
	}
	if deleted, err := service.DeleteMemoryWithForce(ctx, "knowledge.deploy", true); err != nil || !deleted {
		t.Fatalf("memory was not deleted: %v %v", deleted, err)
	}
}
