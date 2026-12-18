package memory

import "testing"

func TestNew(t *testing.T) {
	value := "  Use SQLite  "
	source := "  docs/adr-001.md  "
	got, err := New("project", "decision.database", Decision, &value, nil)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Value != "Use SQLite" || got.Hash == "" {
		t.Fatalf("unexpected memory: %#v", got)
	}
	combined, err := New("project", "decision.database", Decision, &value, &source)
	if err != nil || *combined.Value != "Use SQLite" || *combined.Source != "docs/adr-001.md" {
		t.Fatalf("value and source together rejected: %#v %v", combined, err)
	}
	if _, err := New("project", "bad key", Note, &value, nil); err == nil {
		t.Fatal("invalid key accepted")
	}
	if _, err := New("project", "valid.key", Note, nil, nil); err == nil {
		t.Fatal("empty value and source accepted")
	}
	if link, err := ValidateLink("a.one", "b.two", ""); err != nil || link.Relation != DefaultLinkRelation {
		t.Fatalf("valid link rejected: %#v %v", link, err)
	}
	if _, err := ValidateLink("a.one", "a.one", "related_to"); err == nil {
		t.Fatal("self link accepted")
	}
}
