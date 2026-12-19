package app

import (
	"testing"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/memory"
)

func TestContextGraphProjectsMemoryLinks(t *testing.T) {
	firstVal := "Primary decision"
	secondVal := "Supporting note"
	first, err := memory.New("demo", "decision.one", memory.Decision, &firstVal, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := memory.New("demo", "note.two", memory.Note, &secondVal, nil)
	if err != nil {
		t.Fatal(err)
	}
	nodes := []graph.Node{
		{ID: memoryNodeID(first), Label: first.Key, Kind: graph.KindIntent, Ref: first.Key, Owner: graph.OwnerDurable, State: graph.StateActive, Content: firstVal},
		{ID: memoryNodeID(second), Label: second.Key, Kind: graph.KindKnowledge, Ref: second.Key, Owner: graph.OwnerDurable, State: graph.StateActive, Content: secondVal},
	}
	links := []memory.Link{{FromKey: first.Key, ToKey: second.Key, Relation: "supports"}}
	duplicateEdges := []graph.Edge{{SourceID: memoryNodeID(first), TargetID: memoryNodeID(second), Relation: "supports", Owner: graph.OwnerDurable}}
	current := newContextGraph([]memory.Memory{first, second}, links, nodes, duplicateEdges)
	if len(current.edges) != 1 || current.edges[0].SourceID != memoryNodeID(first) || current.edges[0].TargetID != memoryNodeID(second) || current.edges[0].Relation != "supports" {
		t.Fatalf("memory link was not projected or deduplicated in graph: %#v", current.edges)
	}
}

func TestPPRSeedsKeepSemanticExactAndFTSRanked(t *testing.T) {
	semantic := []semanticMatch{{node: graph.Node{ID: "semantic"}, score: 0.8}}
	seeds := pprSeeds(semantic, []string{"exact1", "exact2"}, []string{"fts1", "fts2"}, 16)
	if seeds["semantic"] != 1 || seeds["exact1"] <= seeds["exact2"] || seeds["fts1"] <= seeds["fts2"] {
		t.Fatalf("unexpected personalized seeds: %#v", seeds)
	}
}

func TestTopicPathsExposeBranches(t *testing.T) {
	nodes := []graph.Node{
		{ID: "intent:rule", Label: "game.lol.play-rule", Kind: graph.KindIntent, Ref: "game.lol.play-rule", Owner: graph.OwnerDurable, State: graph.StateActive},
		{ID: "knowledge:items", Label: "game.lol.items", Kind: graph.KindKnowledge, Ref: "game.lol.items", Owner: graph.OwnerDurable, State: graph.StateActive},
		{ID: "knowledge:discovery", Label: "product.discovery", Kind: graph.KindKnowledge, Ref: "product.discovery", Owner: graph.OwnerDurable, State: graph.StateActive},
	}
	current := newContextGraph(nil, nil, nodes, nil)
	branches := current.branches("game.lol", 10, false)
	if len(branches) != 2 || branches[0] != "game.lol.items" || branches[1] != "game.lol.play-rule" {
		t.Fatalf("unexpected topic branches: %#v", branches)
	}
	found, ok := current.find("game.lol.play-rule")
	if !ok || found.ID != "intent:rule" {
		t.Fatalf("topic path did not resolve: %#v", found)
	}
}
