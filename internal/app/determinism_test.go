package app

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sehwan505/purpory/internal/memory"
)

func TestModelFreeRetrievalRepeatsExactly(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	for _, key := range []string{"database.one", "database.two", "database.three"} {
		value := "Use the project database."
		if _, err := service.Remember(ctx, key, memory.Note, &value, nil); err != nil {
			t.Fatal(err)
		}
	}
	wantQuery, err := service.Query(ctx, "database", 5)
	if err != nil || len(wantQuery.Matches) != 3 {
		t.Fatalf("unexpected initial query: %#v %v", wantQuery, err)
	}
	for i := 0; i < 20; i++ {
		query, err := service.Query(ctx, "database", 5)
		if err != nil || !reflect.DeepEqual(query, wantQuery) {
			t.Fatalf("query changed: %#v != %#v: %v", query, wantQuery, err)
		}
	}
}
