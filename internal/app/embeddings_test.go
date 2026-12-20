package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/memory"
)

func useEmbeddingServer(t *testing.T) {
	t.Helper()
	vector := make([]float64, embeddingDimensions)
	vector[0] = 1
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/embed" {
			http.NotFound(response, request)
			return
		}
		var body struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(response, err.Error(), http.StatusBadRequest)
			return
		}
		vectors := make([][]float64, len(body.Input))
		for index := range vectors {
			vectors[index] = vector
		}
		_ = json.NewEncoder(response).Encode(map[string]any{"embeddings": vectors})
	}))
	t.Cleanup(server.Close)
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)
}

func useSelectiveEmbeddingServer(t *testing.T) <-chan []string {
	t.Helper()
	requests := make(chan []string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(response, err.Error(), http.StatusBadRequest)
			return
		}
		requests <- body.Input
		vectors := make([][]float64, len(body.Input))
		for index, input := range body.Input {
			vectors[index] = make([]float64, embeddingDimensions)
			switch {
			case input == semanticQueryInstruction+"fallback-marker":
				vectors[index][0] = 1
			case strings.Contains(input, "Dense-only"):
				vectors[index][0] = 0.5
				vectors[index][1] = 0.8660254037844386
			default:
				vectors[index][1] = 1
			}
		}
		_ = json.NewEncoder(response).Encode(map[string]any{"embeddings": vectors})
	}))
	t.Cleanup(server.Close)
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)
	return requests
}

func TestEmbeddingBackfillAndSemanticRanking(t *testing.T) {
	useEmbeddingServer(t)
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	value := "Signed cookies hold authenticated browser sessions."
	if _, err := service.Remember(ctx, "decision.auth", memory.Decision, &value, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SelectModel(ctx, "embedding", "tiny-embed"); err != nil {
		t.Fatal(err)
	}
	if result, err := service.SyncEmbeddings(ctx, 0); err != nil || result.Embedded != 1 {
		t.Fatalf("embedding sync failed: %#v %v", result, err)
	}
	if status, err := service.EmbeddingStatus(ctx); err != nil || status.Current != 1 || status.Pending != 0 {
		t.Fatalf("embedding status failed: %#v %v", status, err)
	}
	found, err := service.Query(ctx, "completely unrelated wording", 10)
	if err != nil || len(found.Matches) != 1 || found.Matches[0].Key != "decision.auth" || found.Matches[0].Value != value {
		t.Fatalf("semantic match missing: %#v %v", found, err)
	}
	if len(found.Matches[0].Signals) != 2 || found.Matches[0].Signals[0].Kind != "typed-ppr" || found.Matches[0].Signals[1].Kind != "semantic-seed" {
		t.Fatalf("semantic match signals missing: %#v", found.Matches[0].Signals)
	}
	if found.Meta == nil || !found.Meta.VectorRequested || !found.Meta.VectorUsed || found.Meta.Degraded || len(found.Meta.Warnings) != 0 {
		t.Fatalf("unexpected query meta on healthy semantic search: %#v", found.Meta)
	}
}

func TestQueryFallsBackWhenSemanticSearchTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		select {
		case <-request.Context().Done():
		case <-time.After(semanticQueryTimeout + time.Second):
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	value := "Searchable fallback evidence."
	if _, err := service.Remember(ctx, "knowledge.fallback", memory.Note, &value, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SelectModel(ctx, "embedding", "slow-embed"); err != nil {
		t.Fatal(err)
	}
	nodes, _, err := service.store.Graph(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	candidate := embeddingCandidates(nodes)[0]
	if err := service.store.SaveEmbedding(ctx, "demo", candidate.node.ID, candidate.hash, "slow-embed", make([]float64, embeddingDimensions)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	result, err := service.Query(ctx, "Searchable fallback", 5)
	if err != nil || len(result.Matches) == 0 || time.Since(started) > semanticQueryTimeout+time.Second {
		t.Fatalf("query did not fall back after semantic timeout: %#v %v (%s)", result, err, time.Since(started))
	}
	if result.Meta == nil || !result.Meta.VectorRequested || result.Meta.VectorUsed || !result.Meta.Degraded || len(result.Meta.Warnings) == 0 {
		t.Fatalf("query meta did not surface timeout degradation: %#v", result.Meta)
	}
}

func TestQueryCombinesSemanticAndFTSSeeds(t *testing.T) {
	requests := useSelectiveEmbeddingServer(t)
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	for key, value := range map[string]string{
		"knowledge.dense": "Dense-only project context.",
		"knowledge.exact": "fallback-marker is the exact operational keyword.",
	} {
		value := value
		if _, err := service.Remember(ctx, key, memory.Note, &value, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.SelectModel(ctx, "embedding", "tiny-embed"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SyncEmbeddings(ctx, 0); err != nil {
		t.Fatal(err)
	}
	for _, input := range <-requests {
		if strings.HasPrefix(input, "Instruct:") {
			t.Fatalf("document embedding was instructed: %q", input)
		}
	}
	query := "fallback-marker"
	result, err := service.Query(ctx, query, 5)
	if err != nil || len(result.Matches) != 2 || result.Matches[0].Key != "knowledge.exact" || result.Matches[1].Key != "knowledge.dense" {
		t.Fatalf("semantic and FTS seeds were not combined: %#v %v", result, err)
	}
	if input := <-requests; len(input) != 1 || input[0] != semanticQueryInstruction+query {
		t.Fatalf("query embedding input = %#v", input)
	}
}

func TestSemanticQueryIncludesIngestedKnowledge(t *testing.T) {
	useEmbeddingServer(t)
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "guide.md"), []byte("# Deployment\nShip signed artifacts from tags.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := openTestService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	if _, err := service.Ingest(ctx, root); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 3; index++ {
		value := "Semantic project fact"
		key := "knowledge.topic-" + string(rune('a'+index))
		if _, err := service.Remember(ctx, key, memory.Note, &value, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.SelectModel(ctx, "embedding", "tiny-embed"); err != nil {
		t.Fatal(err)
	}
	before, err := service.EmbeddingStatus(ctx)
	if err != nil || before.Pending < 4 {
		t.Fatalf("graph embedding candidates missing: %#v %v", before, err)
	}
	synced, err := service.SyncEmbeddings(ctx, 0)
	if err != nil || synced.Embedded != before.Pending {
		t.Fatalf("full graph backfill failed: %#v %v", synced, err)
	}
	found, err := service.Query(ctx, "unrelated request wording", 20)
	if err != nil {
		t.Fatal(err)
	}
	observedSeed := false
	for _, match := range found.Matches {
		for _, signal := range match.Signals {
			observedSeed = observedSeed || signal.Kind == "semantic-seed" && match.Node.Kind == graph.KindKnowledge && match.Node.Owner == graph.OwnerObserved
		}
	}
	if !observedSeed {
		t.Fatalf("observed knowledge was not a semantic seed: %#v", found.Matches)
	}
}

func TestQueryReportsDegradedMetaOnHTTPErrorAndZeroValidVectors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		http.Error(response, "embedding service unavailable", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)

	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "degraded.db"), "demo")
	value := "Lexical evidence remains queryable during embedding degradation."
	if _, err := service.Remember(ctx, "knowledge.degraded", memory.Note, &value, nil); err != nil {
		t.Fatal(err)
	}

	// Default (no configured embedding model): vector is not requested and not degraded.
	defaultRes, err := service.Query(ctx, "Lexical evidence", 5)
	if err != nil || len(defaultRes.Matches) == 0 {
		t.Fatalf("default query failed: %#v %v", defaultRes, err)
	}
	if defaultRes.Meta == nil || defaultRes.Meta.VectorRequested || defaultRes.Meta.VectorUsed || defaultRes.Meta.Degraded || len(defaultRes.Meta.Warnings) != 0 {
		t.Fatalf("unexpected default query meta: %#v", defaultRes.Meta)
	}

	// Configure embedding model with zero stored embeddings -> degraded with warning.
	if _, err := service.SelectModel(ctx, "embedding", "broken-embed"); err != nil {
		t.Fatal(err)
	}
	zeroVecRes, err := service.Query(ctx, "Lexical evidence", 5)
	if err != nil || len(zeroVecRes.Matches) == 0 {
		t.Fatalf("zero-vector fallback query failed: %#v %v", zeroVecRes, err)
	}
	if zeroVecRes.Meta == nil || !zeroVecRes.Meta.VectorRequested || zeroVecRes.Meta.VectorUsed || !zeroVecRes.Meta.Degraded || len(zeroVecRes.Meta.Warnings) == 0 {
		t.Fatalf("zero-vector query did not report degraded meta: %#v", zeroVecRes.Meta)
	}

	// Seed a valid embedding so provider.Embed is actually called and fails with HTTP 500.
	nodes, _, err := service.store.Graph(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	candidate := embeddingCandidates(nodes)[0]
	if err := service.store.SaveEmbedding(ctx, "demo", candidate.node.ID, candidate.hash, "broken-embed", make([]float64, embeddingDimensions)); err != nil {
		t.Fatal(err)
	}
	httpErrRes, err := service.Query(ctx, "Lexical evidence", 5)
	if err != nil || len(httpErrRes.Matches) == 0 {
		t.Fatalf("HTTP error fallback query failed: %#v %v", httpErrRes, err)
	}
	if httpErrRes.Meta == nil || !httpErrRes.Meta.VectorRequested || httpErrRes.Meta.VectorUsed || !httpErrRes.Meta.Degraded || len(httpErrRes.Meta.Warnings) == 0 {
		t.Fatalf("HTTP error query did not report degraded meta: %#v", httpErrRes.Meta)
	}
}

func TestRememberPersistsAndReportsWarningWhenEmbeddingFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		http.Error(response, "ollama offline", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)

	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "remember-partial.db"), "demo")
	if _, err := service.SelectModel(ctx, "embedding", "broken-embed"); err != nil {
		t.Fatal(err)
	}
	value := "Durable memory must survive post-commit embedding failures."
	res, err := service.Remember(ctx, "decision.partial", memory.Decision, &value, nil)
	if err != nil {
		t.Fatalf("Remember returned fatal error after DB commit: %v", err)
	}
	if !res.Persisted || res.Action != "created" || res.VersionID == 0 || res.EmbeddingStatus != "failed" || len(res.Warnings) == 0 {
		t.Fatalf("unexpected SaveResult on embedding failure: %#v", res)
	}
	stored, err := service.Memory(ctx, "decision.partial")
	if err != nil || stored.Value == nil || *stored.Value != value {
		t.Fatalf("persisted memory missing from store: %#v %v", stored, err)
	}
}
