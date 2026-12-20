package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/memory"
	"github.com/sehwan505/purpory/internal/store"
)

const embeddingDimensions = 512

const semanticQueryTimeout = 2 * time.Second

const semanticQueryInstruction = "Instruct: Given a project-context search query, retrieve relevant project intent or knowledge that answers the query\nQuery: "

type EmbeddingSyncResult struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Embedded int    `json:"embedded"`
	Current  int    `json:"current"`
}

type EmbeddingStatus struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Current  int    `json:"current"`
	Pending  int    `json:"pending"`
}

type embeddingCandidate struct {
	node graph.Node
	text string
	hash string
}

type semanticMatch struct {
	node  graph.Node
	score float64
}

func (s *Service) EmbeddingStatus(ctx context.Context) (EmbeddingStatus, error) {
	selected, err := s.embeddingModel(ctx)
	if err != nil {
		return EmbeddingStatus{}, err
	}
	nodes, _, err := s.store.Graph(ctx, s.project.ID)
	if err != nil {
		return EmbeddingStatus{}, err
	}
	candidates := embeddingCandidates(nodes)
	existing, err := s.store.Embeddings(ctx, s.project.ID, embeddingIdentity(selected))
	if err != nil {
		return EmbeddingStatus{}, err
	}
	hashes := embeddingHashes(existing)
	result := EmbeddingStatus{Provider: selected.Provider, Model: selected.Model}
	for _, candidate := range candidates {
		if hashes[candidate.node.ID] == candidate.hash {
			result.Current++
		} else {
			result.Pending++
		}
	}
	return result, nil
}

// SyncEmbeddings fills every missing or stale memory/knowledge embedding.
// A positive limit bounds one invocation; zero processes the whole project.
func (s *Service) SyncEmbeddings(ctx context.Context, limit int) (EmbeddingSyncResult, error) {
	selected, err := s.embeddingModel(ctx)
	if err != nil {
		return EmbeddingSyncResult{}, err
	}
	if selected.Model == "" {
		return EmbeddingSyncResult{}, fmt.Errorf("sync embeddings: no embedding model selected")
	}
	nodes, _, err := s.store.Graph(ctx, s.project.ID)
	if err != nil {
		return EmbeddingSyncResult{}, err
	}
	embedded, current, err := s.syncEmbeddingCandidates(ctx, selected, embeddingCandidates(nodes), limit)
	return EmbeddingSyncResult{Provider: selected.Provider, Model: selected.Model, Embedded: embedded, Current: current}, err
}

func (s *Service) syncNodeEmbeddings(ctx context.Context, nodeIDs []string) (string, error) {
	selected, err := s.embeddingModel(ctx)
	if err != nil {
		return "failed", err
	}
	if selected.Model == "" || selected.Source == "default" || len(nodeIDs) == 0 {
		return "skipped", nil
	}
	wanted := map[string]bool{}
	for _, id := range nodeIDs {
		wanted[id] = true
	}
	nodes, _, err := s.store.Graph(ctx, s.project.ID)
	if err != nil {
		return "failed", err
	}
	var candidates []embeddingCandidate
	for _, candidate := range embeddingCandidates(nodes) {
		if wanted[candidate.node.ID] {
			candidates = append(candidates, candidate)
		}
	}
	if _, _, err := s.syncEmbeddingCandidates(ctx, selected, candidates, 0); err != nil {
		return "failed", err
	}
	return "synced", nil
}

func (s *Service) syncEmbeddingCandidates(ctx context.Context, selected ModelSelection, candidates []embeddingCandidate, limit int) (int, int, error) {
	modelID := embeddingIdentity(selected)
	existing, err := s.store.Embeddings(ctx, s.project.ID, modelID)
	if err != nil {
		return 0, 0, err
	}
	provider, err := s.embeddingProvider(ctx, selected.Provider)
	if err != nil {
		return 0, 0, err
	}
	hashes := embeddingHashes(existing)
	current := 0
	pending := make([]embeddingCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if hashes[candidate.node.ID] == candidate.hash {
			current++
		} else {
			pending = append(pending, candidate)
		}
	}
	if limit > 0 && len(pending) > limit {
		pending = pending[:limit]
	}
	embedded := 0
	for start := 0; start < len(pending); start += 32 {
		batch := pending[start:min(start+32, len(pending))]
		texts := make([]string, len(batch))
		for index, candidate := range batch {
			texts[index] = candidate.text
		}
		vectors, err := provider.Embed(ctx, selected.Model, texts, selected.Dimensions)
		if err != nil {
			return embedded, current, err
		}
		for index, candidate := range batch {
			if err := s.store.SaveEmbedding(ctx, s.project.ID, candidate.node.ID, candidate.hash, modelID, vectors[index]); err != nil {
				return embedded, current, err
			}
			embedded++
		}
	}
	return embedded, current, nil
}

func (s *Service) semanticMatches(ctx context.Context, query string, nodes []graph.Node, limit int) ([]semanticMatch, *QueryMeta, error) {
	results, meta, err := s.semanticMatchesBatch(ctx, []string{query}, nodes, limit)
	if err != nil || len(results) == 0 {
		return nil, meta, err
	}
	return results[0], meta, nil
}

func (s *Service) semanticMatchesBatch(ctx context.Context, queries []string, nodes []graph.Node, limit int) ([][]semanticMatch, *QueryMeta, error) {
	meta := &QueryMeta{}
	if len(queries) == 0 {
		return nil, meta, nil
	}
	selected, err := s.embeddingModel(ctx)
	if err != nil {
		return nil, nil, err
	}
	if selected.Model == "" || selected.Source == "default" {
		return make([][]semanticMatch, len(queries)), meta, nil
	}
	meta.VectorRequested = true
	candidates := embeddingCandidates(nodes)
	existing, err := s.store.Embeddings(ctx, s.project.ID, embeddingIdentity(selected))
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]embeddingCandidate{}
	for _, candidate := range candidates {
		byID[candidate.node.ID] = candidate
	}
	valid := map[string][]float64{}
	for _, item := range existing {
		if candidate, found := byID[item.NodeID]; found && candidate.hash == item.ContentHash {
			valid[item.NodeID] = item.Vector
		}
	}
	if len(valid) == 0 {
		meta.Degraded = true
		meta.Warnings = append(meta.Warnings, fmt.Sprintf("semantic search skipped: no current embeddings for %s/%s; fell back to lexical retrieval (run `purpory embed`)", selected.Provider, selected.Model))
		return make([][]semanticMatch, len(queries)), meta, nil
	}
	queryContext, cancel := context.WithTimeout(ctx, semanticQueryTimeout)
	defer cancel()
	provider, err := s.embeddingProvider(ctx, selected.Provider)
	if err != nil {
		meta.Degraded = true
		meta.Warnings = append(meta.Warnings, fmt.Sprintf("semantic search degraded: initialize %s embedding provider: %v; fell back to lexical retrieval", selected.Provider, err))
		return make([][]semanticMatch, len(queries)), meta, nil
	}
	instructed := make([]string, len(queries))
	for index, query := range queries {
		instructed[index] = semanticQueryInstruction + query
	}
	vectors, err := provider.Embed(queryContext, selected.Model, instructed, selected.Dimensions)
	if err != nil {
		meta.Degraded = true
		meta.Warnings = append(meta.Warnings, fmt.Sprintf("semantic search degraded: embedding request failed: %v; fell back to lexical retrieval", err))
		return make([][]semanticMatch, len(queries)), meta, nil
	}
	if len(vectors) != len(queries) {
		return nil, nil, fmt.Errorf("semantic matches: provider returned %d vectors for %d queries", len(vectors), len(queries))
	}
	meta.VectorUsed = true
	results := make([][]semanticMatch, len(queries))
	for queryIndex, queryVector := range vectors {
		for id, vector := range valid {
			results[queryIndex] = append(results[queryIndex], semanticMatch{node: byID[id].node, score: cosine(queryVector, vector)})
		}
		sort.Slice(results[queryIndex], func(i, j int) bool {
			if results[queryIndex][i].score != results[queryIndex][j].score {
				return results[queryIndex][i].score > results[queryIndex][j].score
			}
			return results[queryIndex][i].node.ID < results[queryIndex][j].node.ID
		})
		if limit > 0 && len(results[queryIndex]) > limit {
			results[queryIndex] = results[queryIndex][:limit]
		}
	}
	return results, meta, nil
}

func embeddingIdentity(selected ModelSelection) string {
	if selected.Provider == providerOllama && selected.Dimensions == embeddingDimensions {
		return selected.Model // Preserve existing local embeddings and avoid a needless backfill.
	}
	return fmt.Sprintf("%s/%s#%d", selected.Provider, selected.Model, selected.Dimensions)
}

func pprSeeds(semantic []semanticMatch, exact, fts []string, seedLimit int) map[string]float64 {
	if seedLimit < 16 {
		seedLimit = 16
	}
	result := map[string]float64{}
	if len(semantic) > 0 {
		maximum := semantic[0].score
		weights := make([]float64, len(semantic))
		var total float64
		for index, match := range semantic {
			weights[index] = math.Exp((match.score - maximum) * 8)
			total += weights[index]
		}
		for index, match := range semantic {
			result[match.node.ID] += weights[index] / total
		}
	}
	addRankedSeeds(result, exact, seedLimit, 1.0)
	addRankedSeeds(result, fts, seedLimit, 1.0)
	return result
}

func addRankedSeeds(destination map[string]float64, ids []string, limit int, scale float64) {
	if len(ids) == 0 {
		return
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	var total float64
	for index := range ids {
		total += 1 / float64(index+1)
	}
	for index, id := range ids {
		destination[id] += scale * (1 / float64(index+1)) / total
	}
}

func embeddingCandidates(nodes []graph.Node) []embeddingCandidate {
	result := make([]embeddingCandidate, 0, len(nodes))
	for _, node := range nodes {
		if node.State != graph.StateActive || (node.Kind != graph.KindIntent && node.Kind != graph.KindKnowledge && node.Kind != graph.KindReference) {
			continue
		}
		text := strings.Join([]string{node.Label, node.Kind, node.Subkind, node.MaterialURI, node.Locator, node.Content}, "\n")
		result = append(result, embeddingCandidate{node: node, text: text, hash: sha256Hex(text)})
	}
	return result
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func embeddingHashes(items []store.Embedding) map[string]string {
	result := make(map[string]string, len(items))
	for _, item := range items {
		result[item.NodeID] = item.ContentHash
	}
	return result
}

func memoryNodeID(entry memory.Memory) string {
	return graph.ReferenceID(entry.Kind.NodeKind(), entry.Key)
}

func cosine(left, right []float64) float64 {
	if len(left) == 0 || len(left) != len(right) {
		return 0
	}
	var dot, leftNorm, rightNorm float64
	for index := range left {
		dot += left[index] * right[index]
		leftNorm += left[index] * left[index]
		rightNorm += right[index] * right[index]
	}
	if leftNorm == 0 || rightNorm == 0 {
		return 0
	}
	return dot / math.Sqrt(leftNorm*rightNorm)
}
