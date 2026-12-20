package app

import (
	"context"
	"sort"
	"strings"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/memory"
)

type contextGraph struct {
	nodes        []graph.Node
	edges        []graph.Edge
	memoryByNode map[string]memory.Memory
	memoryByKey  map[string]memory.Memory
	links        []memory.Link
}

func (s *Service) contextGraph(ctx context.Context) (contextGraph, error) {
	memories, err := s.store.Memories(ctx, s.project.ID, "")
	if err != nil {
		return contextGraph{}, err
	}
	links, err := s.store.Links(ctx, s.project.ID, "")
	if err != nil {
		return contextGraph{}, err
	}
	nodes, edges, err := s.store.Graph(ctx, s.project.ID)
	if err != nil {
		return contextGraph{}, err
	}
	return newContextGraph(memories, links, nodes, edges), nil
}

func (s *Service) memoryContextGraph(ctx context.Context) (contextGraph, error) {
	memories, err := s.store.Memories(ctx, s.project.ID, "")
	if err != nil {
		return contextGraph{}, err
	}
	links, err := s.store.Links(ctx, s.project.ID, "")
	if err != nil {
		return contextGraph{}, err
	}
	nodes := make([]graph.Node, len(memories))
	for index, entry := range memories {
		nodes[index] = memoryGraphNode(entry)
	}
	return newContextGraph(memories, links, nodes, nil), nil
}

func memoryGraphNode(entry memory.Memory) graph.Node {
	content := ""
	if entry.Value != nil {
		content = *entry.Value
	} else if entry.Source != nil {
		content = *entry.Source
	}
	source := ""
	if entry.Source != nil {
		source = *entry.Source
	}
	kind := entry.Kind.NodeKind()
	return graph.Node{
		ID:          graph.ReferenceID(kind, entry.Key),
		Label:       entry.Key,
		Kind:        kind,
		Subkind:     string(entry.Kind),
		Ref:         entry.Key,
		Owner:       graph.OwnerDurable,
		State:       graph.StateActive,
		Provenance:  "memory",
		MaterialURI: source,
		Content:     content,
	}
}

func newContextGraph(memories []memory.Memory, links []memory.Link, nodes []graph.Node, edges []graph.Edge) contextGraph {
	result := contextGraph{
		nodes:        nodes,
		memoryByNode: make(map[string]memory.Memory, len(memories)),
		memoryByKey:  make(map[string]memory.Memory, len(memories)),
		links:        links,
	}
	nodeByKey := make(map[string]string, len(memories))
	for index := range result.nodes {
		result.nodes[index].Path = graph.TopicPath(result.nodes[index])
	}
	for _, entry := range memories {
		id := memoryNodeID(entry)
		result.memoryByNode[id] = entry
		result.memoryByKey[entry.Key] = entry
		nodeByKey[entry.Key] = id
	}
	seenEdges := make(map[string]bool, len(edges)+len(links))
	addEdge := func(edge graph.Edge) {
		key := edge.SourceID + "\x00" + edge.TargetID + "\x00" + edge.Relation
		if !seenEdges[key] {
			seenEdges[key] = true
			result.edges = append(result.edges, edge)
		}
	}
	for _, edge := range edges {
		addEdge(edge)
	}
	for _, link := range links {
		sourceID, sourceOK := nodeByKey[link.FromKey]
		targetID, targetOK := nodeByKey[link.ToKey]
		if sourceOK && targetOK {
			addEdge(graph.Edge{
				SourceID:   sourceID,
				TargetID:   targetID,
				Relation:   link.Relation,
				Owner:      graph.OwnerDurable,
				Provenance: "memory-link",
			})
		}
	}
	sort.Slice(result.nodes, func(i, j int) bool {
		leftIntent := result.nodes[i].Kind == graph.KindIntent
		rightIntent := result.nodes[j].Kind == graph.KindIntent
		if leftIntent != rightIntent {
			return leftIntent
		}
		if result.nodes[i].Label != result.nodes[j].Label {
			return result.nodes[i].Label < result.nodes[j].Label
		}
		return result.nodes[i].ID < result.nodes[j].ID
	})
	return result
}

func (g contextGraph) find(query string) (graph.Node, bool) {
	query = strings.TrimSpace(query)
	if query == "" {
		return graph.Node{}, false
	}
	for _, node := range g.nodes {
		if node.ID == query || node.Label == query || node.Path == query {
			return node, true
		}
	}
	for _, node := range g.nodes {
		if node.Kind == graph.KindMaterial && node.MaterialURI == query {
			return node, true
		}
	}
	for _, node := range g.nodes {
		if node.MaterialURI != "" && node.Locator != "" && node.MaterialURI+"#"+node.Locator == query {
			return node, true
		}
	}
	return graph.Node{}, false
}

func (g contextGraph) isVerifiedMemory(nodeID string) bool {
	entry, ok := g.memoryByNode[nodeID]
	return ok && entry.Status == memory.StatusVerified
}

func (g contextGraph) seeds(query string, verifiedOnly bool) []string {
	query = strings.ToLower(strings.TrimSpace(query))
	var result []string
	for _, node := range g.nodes {
		if verifiedOnly && !g.isVerifiedMemory(node.ID) {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(strings.Join([]string{node.ID, node.Path, node.Label, node.Kind, node.MaterialURI, node.Locator, node.Content}, " ")), query) {
			result = append(result, node.ID)
		}
	}
	return result
}

func (g contextGraph) branches(prefix string, limit int, verifiedOnly bool) []string {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), ".")
	seen := map[string]bool{}
	var result []string
	for _, node := range g.nodes {
		if verifiedOnly && !g.isVerifiedMemory(node.ID) {
			continue
		}
		path := node.Path
		if path == "" || path != prefix && !strings.HasPrefix(path, prefix+".") {
			continue
		}
		branch := path
		if rest := strings.TrimPrefix(path, prefix+"."); path != prefix {
			if segment, _, found := strings.Cut(rest, "."); found {
				branch = prefix + "." + segment
			}
		}
		if !seen[branch] {
			seen[branch] = true
			result = append(result, branch)
		}
	}
	sort.Strings(result)
	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result
}
