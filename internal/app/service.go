// Package app coordinates Purpory's memory, retrieval, linking, and optional ingestion services.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sehwan505/purpory/internal/credential"
	"github.com/sehwan505/purpory/internal/extract"
	"github.com/sehwan505/purpory/internal/graph"
	"github.com/sehwan505/purpory/internal/material"
	"github.com/sehwan505/purpory/internal/memory"
	"github.com/sehwan505/purpory/internal/ollama"
	"github.com/sehwan505/purpory/internal/project"
	"github.com/sehwan505/purpory/internal/resolve"
	"github.com/sehwan505/purpory/internal/store"
)

const (
	Version         = "0.1.0"
	DefaultGetDepth = 1
	MaximumGetDepth = 5
)

type Service struct {
	project     project.Project
	store       *store.Store
	ollama      *ollama.Client
	ollamaURL   string
	credentials credentialStore
	ingest      sync.Mutex
}

type Status struct {
	Version string          `json:"version"`
	Project project.Project `json:"project"`
}

type RememberOptions struct {
	Pin      bool
	Unpin    bool
	Verified bool
	Force    bool
}

type QueryOptions struct {
	Limit        int
	VerifiedOnly bool
	MemoryOnly   bool
	NoEmbed      bool
}

type QueryResult struct {
	Matches []QueryMatch `json:"matches"`
	Paths   []string     `json:"paths,omitempty"`
	Meta    *QueryMeta   `json:"meta,omitempty"`
}

type QueryMeta struct {
	VectorRequested bool     `json:"vectorRequested"`
	VectorUsed      bool     `json:"vectorUsed"`
	Degraded        bool     `json:"degraded"`
	Warnings        []string `json:"warnings,omitempty"`
}

type QueryMatch struct {
	Key            string          `json:"key,omitempty"`
	Kind           string          `json:"kind"`
	Label          string          `json:"label"`
	Value          string          `json:"value,omitempty"`
	Source         string          `json:"source,omitempty"`
	Pinned         bool            `json:"pinned,omitempty"`
	Status         memory.Status   `json:"status,omitempty"`
	UpdatedAt      string          `json:"updatedAt,omitempty"`
	Contradictions []Contradiction `json:"contradictions,omitempty"`
	SupersededBy   []string        `json:"supersededBy,omitempty"`
	Node           graph.Node      `json:"node"`
	Signals        []QuerySignal   `json:"signals"`
}

type QuerySignal struct {
	Kind  string  `json:"kind"`
	Score float64 `json:"score,omitempty"`
}

type LineageEntry struct {
	Key         string        `json:"key"`
	Kind        memory.Kind   `json:"kind"`
	Status      memory.Status `json:"status"`
	Pinned      bool          `json:"pinned"`
	Depth       int           `json:"depth"`
	ViaRelation string        `json:"viaRelation"`
	FromKey     string        `json:"fromKey"`
	Summary     string        `json:"summary,omitempty"`
	Source      string        `json:"source,omitempty"`
	UpdatedAt   string        `json:"updatedAt,omitempty"`
}

type GetResult struct {
	Memory         *memory.Memory  `json:"memory,omitempty"`
	Links          []memory.Link   `json:"links,omitempty"`
	Contradictions []Contradiction `json:"contradictions,omitempty"`
	SupersededBy   []string        `json:"supersededBy,omitempty"`
	Lineage        []LineageEntry  `json:"lineage,omitempty"`
	Node           *graph.Node     `json:"node,omitempty"`
}

type IngestResult struct {
	Path          string           `json:"path"`
	MaterialCount int              `json:"materialCount"`
	Processed     int              `json:"extracted"`
	EntityCount   int              `json:"entityCount"`
	RelationCount int              `json:"relationCount"`
	Changes       material.Changes `json:"changes"`
	Warnings      []string         `json:"warnings,omitempty"`
}

func AddProject(ctx context.Context, databasePath, id, name, description string) (project.Project, error) {
	validated, err := project.ValidateID(id)
	if err != nil {
		return project.Project{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = validated
	}
	database, err := store.Open(ctx, databasePath)
	if err != nil {
		return project.Project{}, err
	}
	defer database.Close()
	current := project.Project{ID: validated, Name: name, Description: strings.TrimSpace(description)}
	if err := database.SaveProject(ctx, current); err != nil {
		return project.Project{}, err
	}
	return current, nil
}

func ListProjects(ctx context.Context, databasePath string) ([]project.Project, string, error) {
	database, err := store.Open(ctx, databasePath)
	if err != nil {
		return nil, "", err
	}
	defer database.Close()
	values, err := database.Projects(ctx)
	if err != nil {
		return nil, "", err
	}
	defaultID, err := database.DefaultProject(ctx)
	if err != nil {
		return nil, "", err
	}
	return values, defaultID, nil
}

func UseProject(ctx context.Context, databasePath, id string) (project.Project, error) {
	database, err := store.Open(ctx, databasePath)
	if err != nil {
		return project.Project{}, err
	}
	defer database.Close()
	return database.SetDefaultProject(ctx, id)
}

func RemoveProject(ctx context.Context, databasePath, id string) (bool, error) {
	database, err := store.Open(ctx, databasePath)
	if err != nil {
		return false, err
	}
	defer database.Close()
	return database.RemoveProject(ctx, id)
}

// Open opens the resolved Project without requiring any local directory or Git repository.
func Open(ctx context.Context, databasePath, projectID string) (*Service, error) {
	requestedID, err := project.RequestedID(projectID)
	if err != nil {
		return nil, err
	}
	database, err := store.Open(ctx, databasePath)
	if err != nil {
		return nil, err
	}
	registered, err := database.ResolveProject(ctx, requestedID)
	if err != nil {
		database.Close()
		return nil, err
	}
	service, err := newService(ctx, databasePath, database)
	if err != nil {
		database.Close()
		return nil, err
	}
	service.project = registered
	return service, nil
}

// OpenGlobal opens global settings and provider credentials without requiring a registered Project.
func OpenGlobal(ctx context.Context, databasePath string) (*Service, error) {
	database, err := store.Open(ctx, databasePath)
	if err != nil {
		return nil, err
	}
	service, err := newService(ctx, databasePath, database)
	if err != nil {
		database.Close()
		return nil, err
	}
	return service, nil
}

func newService(_ context.Context, databasePath string, database *store.Store) (*Service, error) {
	ollamaURL := strings.TrimSpace(os.Getenv("PURPORY_OLLAMA_URL"))
	if ollamaURL == "" {
		ollamaURL = "http://127.0.0.1:11434"
	}
	client, err := ollama.New(ollamaURL, 5*time.Second)
	if err != nil {
		return nil, err
	}
	// ponytail: a sibling key protects database-only copies; replace this key source when deployments need separate custody.
	credentials, err := credential.NewEncrypted(database, databasePath+".key")
	if err != nil {
		return nil, err
	}
	return &Service{
		store: database, ollama: client, ollamaURL: ollamaURL, credentials: credentials,
	}, nil
}

func (s *Service) Close() error {
	return s.store.Close()
}

func (s *Service) Status() Status {
	return Status{Version: Version, Project: s.project}
}

func (s *Service) Remember(ctx context.Context, key string, kind memory.Kind, value, source *string) (store.SaveResult, error) {
	return s.RememberWithOptions(ctx, key, kind, value, source, RememberOptions{})
}

func (s *Service) RememberWithOptions(ctx context.Context, key string, kind memory.Kind, value, source *string, opts RememberOptions) (store.SaveResult, error) {
	if opts.Pin && opts.Unpin {
		return store.SaveResult{}, errors.New("remember: --pin and --unpin cannot be combined")
	}
	saveOpts := store.SaveOptions{
		Force: opts.Force,
	}
	if opts.Pin {
		saveOpts.PinSet = true
		saveOpts.Pinned = true
	} else if opts.Unpin {
		saveOpts.PinSet = true
		saveOpts.Pinned = false
	}
	if opts.Verified {
		saveOpts.StatusSet = true
		saveOpts.Status = memory.StatusVerified
	}
	if value == nil && source == nil && (saveOpts.PinSet || saveOpts.StatusSet) {
		result, err := s.store.UpdateMemoryMetadata(ctx, s.project.ID, key, saveOpts)
		if err != nil {
			return store.SaveResult{}, err
		}
		result.Persisted = true
		result.EmbeddingStatus = "skipped"
		return result, nil
	}
	if kind == "" {
		kind = memory.Note
		saveOpts.PreserveKind = true
	}
	entry, err := memory.New(s.project.ID, key, kind, value, source)
	if err != nil {
		return store.SaveResult{}, err
	}
	result, err := s.store.SaveMemoryWithOptions(ctx, entry, saveOpts)
	if err != nil {
		return store.SaveResult{}, err
	}
	if result.Kind != "" {
		entry.Kind = result.Kind
	}
	result.Persisted = true
	embeddingStatus, embedErr := s.syncMemoryEmbeddings(ctx, []memory.Memory{entry})
	result.EmbeddingStatus = embeddingStatus
	if embedErr != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("sync embeddings: %v", embedErr))
	}
	similar, similarErr := s.findSimilarKeys(ctx, entry)
	if similarErr != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("find similar keys: %v", similarErr))
	} else {
		result.SimilarKeys = similar
	}
	return result, nil
}

func (s *Service) RememberBatch(ctx context.Context, ops []store.BatchOperation, force bool) (store.BatchResult, error) {
	result, affectedKeys, err := s.store.SaveBatch(ctx, s.project.ID, ops, force)
	if err != nil {
		return store.BatchResult{}, err
	}
	result.Persisted = true
	if len(affectedKeys) == 0 {
		result.EmbeddingStatus = "skipped"
		return result, nil
	}
	entries, err := s.store.MemoriesByKeys(ctx, s.project.ID, affectedKeys)
	if err != nil {
		result.EmbeddingStatus = "failed"
		result.Warnings = append(result.Warnings, fmt.Sprintf("sync embeddings: load saved memories: %v", err))
		return result, nil
	}
	embeddingStatus, embedErr := s.syncMemoryEmbeddings(ctx, entries)
	result.EmbeddingStatus = embeddingStatus
	if embedErr != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("sync embeddings: %v", embedErr))
	}
	return result, nil
}

func (s *Service) Memories(ctx context.Context, prefix string) ([]memory.Memory, error) {
	return s.MemoriesFiltered(ctx, store.MemoryFilter{Prefix: prefix})
}

func (s *Service) MemoriesFiltered(ctx context.Context, filter store.MemoryFilter) ([]memory.Memory, error) {
	return s.store.MemoriesFiltered(ctx, s.project.ID, filter)
}

func (s *Service) BriefMemories(ctx context.Context, prefix string) ([]BriefMemory, error) {
	return s.BriefMemoriesFiltered(ctx, store.MemoryFilter{Prefix: prefix})
}

func (s *Service) BriefMemoriesFiltered(ctx context.Context, filter store.MemoryFilter) ([]BriefMemory, error) {
	limit := filter.Limit
	filter.Limit = 0
	memories, err := s.store.MemoriesFiltered(ctx, s.project.ID, filter)
	if err != nil {
		return nil, err
	}
	sort.Slice(memories, func(i, j int) bool {
		if memories[i].Pinned != memories[j].Pinned {
			return memories[i].Pinned
		}
		leftDecision := memories[i].Kind == memory.Decision
		rightDecision := memories[j].Kind == memory.Decision
		if leftDecision != rightDecision {
			return leftDecision
		}
		if memories[i].UpdatedAt != memories[j].UpdatedAt {
			return memories[i].UpdatedAt > memories[j].UpdatedAt
		}
		return memories[i].Key < memories[j].Key
	})
	if limit > 0 && len(memories) > limit {
		memories = memories[:limit]
	}
	items := make([]BriefMemory, len(memories))
	for index, entry := range memories {
		source := ""
		if entry.Source != nil {
			source = *entry.Source
		}
		items[index] = BriefMemory{
			Key:       entry.Key,
			Kind:      entry.Kind,
			Pinned:    entry.Pinned,
			Status:    entry.Status,
			UpdatedAt: entry.UpdatedAt,
			Summary:   summarizeMemory(entry, briefSummaryMaxRunes),
			Source:    source,
		}
	}
	return items, nil
}

func (s *Service) Memory(ctx context.Context, key string) (memory.Memory, error) {
	return s.store.Memory(ctx, s.project.ID, strings.TrimSpace(key))
}

func (s *Service) MemoryVersions(ctx context.Context, key string) ([]memory.Version, error) {
	return s.store.MemoryVersions(ctx, s.project.ID, strings.TrimSpace(key))
}

func (s *Service) DeleteMemory(ctx context.Context, key string) (bool, error) {
	return s.DeleteMemoryWithForce(ctx, key, false)
}

func (s *Service) DeleteMemoryWithForce(ctx context.Context, key string, force bool) (bool, error) {
	return s.store.DeleteMemoryWithForce(ctx, s.project.ID, key, force)
}

func (s *Service) Link(ctx context.Context, fromKey, toKey, relation string) (memory.Link, error) {
	return s.store.SaveLink(ctx, s.project.ID, fromKey, toKey, relation)
}

func (s *Service) Unlink(ctx context.Context, fromKey, toKey, relation string) (bool, error) {
	return s.store.DeleteLink(ctx, s.project.ID, fromKey, toKey, relation)
}

func (s *Service) Links(ctx context.Context, key string) ([]memory.Link, error) {
	return s.store.Links(ctx, s.project.ID, key)
}

func (s *Service) Get(ctx context.Context, key string) (GetResult, error) {
	return s.GetWithDepth(ctx, key, DefaultGetDepth)
}

func (s *Service) GetWithDepth(ctx context.Context, key string, depth int) (GetResult, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return GetResult{}, errors.New("get memory: key is required")
	}
	if depth < DefaultGetDepth || depth > MaximumGetDepth {
		return GetResult{}, fmt.Errorf("get depth must be between %d and %d", DefaultGetDepth, MaximumGetDepth)
	}
	entry, err := s.store.Memory(ctx, s.project.ID, key)
	if err == nil {
		return s.buildMemoryGetResult(ctx, entry, nil, depth)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return GetResult{}, err
	}
	// Fallback to TopicPath/node lookup; if it resolves to a durable memory, return Memory + Links.
	contextGraph, graphErr := s.contextGraph(ctx)
	if graphErr != nil {
		return GetResult{}, graphErr
	}
	node, found := contextGraph.find(key)
	if !found {
		return GetResult{}, fmt.Errorf("get %q: %w", key, sql.ErrNoRows)
	}
	if entry, ok := contextGraph.memoryByNode[node.ID]; ok {
		return s.buildMemoryGetResult(ctx, entry, contextGraph.memoryByKey, depth)
	}
	return GetResult{Node: &node}, nil
}

func (s *Service) buildMemoryGetResult(ctx context.Context, entry memory.Memory, cached map[string]memory.Memory, depth int) (GetResult, error) {
	links, err := s.store.Links(ctx, s.project.ID, entry.Key)
	if err != nil {
		return GetResult{}, err
	}
	var lookupErr error
	loaded := cached
	if loaded == nil {
		loaded = map[string]memory.Memory{entry.Key: entry}
	}
	lookup := func(targetKey string) (memory.Memory, bool) {
		if found, ok := loaded[targetKey]; ok {
			return found, true
		}
		if cached != nil || lookupErr != nil {
			return memory.Memory{}, false
		}
		other, err := s.store.Memory(ctx, s.project.ID, targetKey)
		if err == nil {
			loaded[targetKey] = other
			return other, true
		}
		if !errors.Is(err, sql.ErrNoRows) {
			lookupErr = err
		}
		return memory.Memory{}, false
	}
	logic := analyzeMemoryLogic(entry, links, false, lookup)
	if lookupErr != nil {
		return GetResult{}, lookupErr
	}
	var lineage []LineageEntry
	if depth > 1 {
		lineage, err = s.collectLineage(ctx, entry.Key, depth, loaded)
		if err != nil {
			return GetResult{}, err
		}
	}
	return GetResult{
		Memory:         &entry,
		Links:          links,
		Contradictions: logic.Contradictions,
		SupersededBy:   logic.SupersededBy,
		Lineage:        lineage,
	}, nil
}

func (s *Service) collectLineage(ctx context.Context, rootKey string, maxDepth int, loaded map[string]memory.Memory) ([]LineageEntry, error) {
	allLinks, err := s.store.Links(ctx, s.project.ID, "")
	if err != nil {
		return nil, err
	}
	type neighbor struct {
		key      string
		relation string
	}
	adj := make(map[string][]neighbor)
	for _, link := range allLinks {
		adj[link.FromKey] = append(adj[link.FromKey], neighbor{key: link.ToKey, relation: link.Relation})
		adj[link.ToKey] = append(adj[link.ToKey], neighbor{key: link.FromKey, relation: link.Relation})
	}
	for key := range adj {
		neighbors := adj[key]
		sort.Slice(neighbors, func(i, j int) bool {
			if neighbors[i].key != neighbors[j].key {
				return neighbors[i].key < neighbors[j].key
			}
			return neighbors[i].relation < neighbors[j].relation
		})
		adj[key] = neighbors
	}

	type queueItem struct {
		key   string
		depth int
	}
	type hopRecord struct {
		key         string
		depth       int
		viaRelation string
		fromKey     string
	}
	visited := map[string]bool{rootKey: true}
	queue := []queueItem{{key: rootKey, depth: 0}}
	var hops []hopRecord
	var missingKeys []string
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.depth >= maxDepth {
			continue
		}
		for _, next := range adj[current.key] {
			if visited[next.key] {
				continue
			}
			visited[next.key] = true
			nextDepth := current.depth + 1
			hops = append(hops, hopRecord{
				key:         next.key,
				depth:       nextDepth,
				viaRelation: next.relation,
				fromKey:     current.key,
			})
			if _, ok := loaded[next.key]; !ok {
				missingKeys = append(missingKeys, next.key)
			}
			if nextDepth < maxDepth {
				queue = append(queue, queueItem{key: next.key, depth: nextDepth})
			}
		}
	}
	if len(hops) == 0 {
		return nil, nil
	}
	if len(missingKeys) > 0 {
		fetched, err := s.store.MemoriesByKeys(ctx, s.project.ID, missingKeys)
		if err != nil {
			return nil, err
		}
		for _, item := range fetched {
			loaded[item.Key] = item
		}
	}
	lineage := make([]LineageEntry, 0, len(hops))
	for _, hop := range hops {
		other, ok := loaded[hop.key]
		if !ok {
			continue
		}
		source := ""
		if other.Source != nil {
			source = *other.Source
		}
		lineage = append(lineage, LineageEntry{
			Key:         other.Key,
			Kind:        other.Kind,
			Status:      other.Status,
			Pinned:      other.Pinned,
			Depth:       hop.depth,
			ViaRelation: hop.viaRelation,
			FromKey:     hop.fromKey,
			Summary:     summarizeMemory(other, contradictionMaxRunes),
			Source:      source,
			UpdatedAt:   other.UpdatedAt,
		})
	}
	sort.Slice(lineage, func(i, j int) bool {
		if lineage[i].Depth != lineage[j].Depth {
			return lineage[i].Depth < lineage[j].Depth
		}
		return lineage[i].Key < lineage[j].Key
	})
	return lineage, nil
}

func (s *Service) Query(ctx context.Context, query string, limit int) (QueryResult, error) {
	return s.QueryWithOptions(ctx, query, QueryOptions{Limit: limit})
}

func (s *Service) QueryWithOptions(ctx context.Context, query string, opts QueryOptions) (QueryResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return QueryResult{}, errors.New("query context: query is empty")
	}
	limit := opts.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	memoryOnly := opts.MemoryOnly || opts.VerifiedOnly
	var (
		contextGraph contextGraph
		err          error
	)
	if memoryOnly {
		contextGraph, err = s.memoryContextGraph(ctx)
	} else {
		contextGraph, err = s.contextGraph(ctx)
	}
	if err != nil {
		return QueryResult{}, err
	}

	seedLimit := max(limit, 16)
	ftsIDs, err := s.store.SearchFTSFiltered(ctx, s.project.ID, query, max(seedLimit*2, 32), store.FTSFilter{
		MemoryOnly:   memoryOnly,
		VerifiedOnly: opts.VerifiedOnly,
	})
	if err != nil {
		return QueryResult{}, err
	}
	var (
		semantic  []semanticMatch
		queryMeta *QueryMeta
	)
	if opts.NoEmbed {
		queryMeta = &QueryMeta{}
	} else {
		semanticNodes := contextGraph.nodes
		if opts.VerifiedOnly {
			semanticNodes = make([]graph.Node, 0, len(contextGraph.nodes))
			for _, node := range contextGraph.nodes {
				if contextGraph.isVerifiedMemory(node.ID) {
					semanticNodes = append(semanticNodes, node)
				}
			}
		}
		semantic, queryMeta, err = s.semanticMatches(ctx, query, semanticNodes, min(limit, 8))
		if err != nil {
			return QueryResult{}, err
		}
	}
	exactIDs := contextGraph.seeds(query, opts.VerifiedOnly)
	ranked := graph.TypedPPR(contextGraph.nodes, contextGraph.edges, pprSeeds(semantic, exactIDs, ftsIDs, seedLimit))
	byID := make(map[string]graph.Node, len(contextGraph.nodes))
	for _, node := range contextGraph.nodes {
		byID[node.ID] = node
	}
	semanticScores := map[string]float64{}
	for _, match := range semantic {
		semanticScores[match.node.ID] = match.score
	}
	ftsSet := map[string]bool{}
	for _, id := range ftsIDs {
		ftsSet[id] = true
	}
	exactSet := map[string]bool{}
	for _, id := range exactIDs {
		exactSet[id] = true
	}
	linksByKey := make(map[string][]memory.Link, len(contextGraph.links))
	for _, link := range contextGraph.links {
		linksByKey[link.FromKey] = append(linksByKey[link.FromKey], link)
		linksByKey[link.ToKey] = append(linksByKey[link.ToKey], link)
	}
	lookupMemory := func(key string) (memory.Memory, bool) {
		entry, ok := contextGraph.memoryByKey[key]
		return entry, ok
	}

	type scoredMatch struct {
		match QueryMatch
		score float64
		id    string
	}
	scored := make([]scoredMatch, 0, len(ranked))
	for _, rank := range ranked {
		node, found := byID[rank.NodeID]
		if !found || strings.TrimSpace(node.Content) == "" && strings.TrimSpace(node.MaterialURI) == "" && !exactSet[node.ID] && !ftsSet[node.ID] {
			continue
		}
		entry, isMemory := contextGraph.memoryByNode[node.ID]
		if opts.VerifiedOnly && (!isMemory || entry.Status != memory.StatusVerified) {
			continue
		}

		signals := []QuerySignal{{Kind: "typed-ppr", Score: rank.Score}}
		if score, found := semanticScores[node.ID]; found {
			signals = append(signals, QuerySignal{Kind: "semantic-seed", Score: score})
		}
		if ftsSet[node.ID] {
			signals = append(signals, QuerySignal{Kind: "fts"})
		}
		if exactSet[node.ID] {
			signals = append(signals, QuerySignal{Kind: "exact"})
		}
		adjusted := rank.Score
		match := QueryMatch{
			Kind:    node.Kind,
			Label:   node.Label,
			Value:   node.Content,
			Source:  nodeLocation(node),
			Node:    node,
			Signals: signals,
		}
		if isMemory {
			match.Key = entry.Key
			match.Kind = string(entry.Kind)
			match.Pinned = entry.Pinned
			match.Status = entry.Status
			match.UpdatedAt = entry.UpdatedAt
			if entry.Value != nil {
				match.Value = *entry.Value
			} else {
				match.Value = ""
			}
			if entry.Source != nil {
				match.Source = *entry.Source
			} else {
				match.Source = ""
			}
			match.Node.Content = ""
			match.Node.MaterialURI = ""
			logic := analyzeMemoryLogic(entry, linksByKey[entry.Key], opts.VerifiedOnly, lookupMemory)
			match.Contradictions = logic.Contradictions
			match.SupersededBy = logic.SupersededBy
			if entry.Pinned && !logic.SupersededForRanking {
				adjusted *= pinnedRankMultiplier
				match.Signals = append(match.Signals, QuerySignal{Kind: "pinned", Score: pinnedRankMultiplier})
			}
			if logic.SupersededForRanking {
				adjusted *= supersededRankMultiplier
				match.Signals = append(match.Signals, QuerySignal{Kind: "superseded", Score: supersededRankMultiplier})
			}
		}
		scored = append(scored, scoredMatch{match: match, score: adjusted, id: node.ID})
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].id < scored[j].id
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	matches := make([]QueryMatch, len(scored))
	for index, item := range scored {
		matches[index] = item.match
	}
	return QueryResult{
		Matches: matches,
		Paths:   contextGraph.branches(query, limit, opts.VerifiedOnly),
		Meta:    queryMeta,
	}, nil
}

// Ingest optionally scans a local directory or file into the project's observed
// search index, updating only the ingested path scope while preserving materials
// previously ingested from other paths.
func (s *Service) Ingest(ctx context.Context, targetPath string) (IngestResult, error) {
	s.ingest.Lock()
	defer s.ingest.Unlock()
	revision, err := s.store.KnowledgeRevision(ctx, s.project.ID)
	if err != nil {
		return IngestResult{}, err
	}
	scope, discovered, err := material.DiscoverPath(ctx, targetPath)
	if err != nil {
		return IngestResult{}, err
	}
	for index := range discovered {
		discovered[index].Processor = extract.Processor(discovered[index])
	}
	sort.Slice(discovered, func(i, j int) bool { return discovered[i].URI < discovered[j].URI })
	stored, err := s.store.Materials(ctx, s.project.ID)
	if err != nil {
		return IngestResult{}, err
	}
	var inScopePrevious, retainedMaterials []material.Material
	for _, item := range stored {
		if scope.Matches(item.URI) {
			inScopePrevious = append(inScopePrevious, item)
		} else {
			retainedMaterials = append(retainedMaterials, item)
		}
	}
	changes, changed := material.Diff(inScopePrevious, discovered)
	allMaterials := append(retainedMaterials, discovered...)
	sort.Slice(allMaterials, func(i, j int) bool { return allMaterials[i].URI < allMaterials[j].URI })
	oldNodes, oldClaims, err := s.store.Knowledge(ctx, s.project.ID)
	if err != nil {
		return IngestResult{}, err
	}
	keptIDs := make(map[string]bool, len(allMaterials))
	for _, value := range allMaterials {
		keptIDs[value.ID] = true
	}
	changedIDs := make(map[string]bool, len(changed))
	for _, value := range changed {
		changedIDs[value.ID] = true
	}
	var nodes []graph.Node
	for _, node := range oldNodes {
		if keptIDs[node.MaterialID] && !changedIDs[node.MaterialID] {
			nodes = append(nodes, node)
		}
	}
	var claims []graph.Claim
	for _, claim := range oldClaims {
		if keptIDs[claim.MaterialID] && !changedIDs[claim.MaterialID] {
			claims = append(claims, claim)
		}
	}
	result := IngestResult{Path: scope.Root, MaterialCount: len(discovered), Processed: len(changed), Changes: changes}
	for _, value := range changed {
		facts, extractErr := extract.Material(ctx, scope.Root, value)
		if errors.Is(extractErr, extract.ErrMaterialChanged) {
			return IngestResult{}, extractErr
		}
		nodes = append(nodes, facts.Nodes...)
		claims = append(claims, facts.Claims...)
		if extractErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("extract %s: %v", value.URI, extractErr))
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	sort.Slice(claims, func(i, j int) bool {
		left, right := claims[i], claims[j]
		return left.MaterialID+left.SourceID+left.TargetID+left.TargetLabel+left.Relation < right.MaterialID+right.SourceID+right.TargetID+right.TargetLabel+right.Relation
	})
	edges := resolve.Claims(nodes, claims)
	if err := s.store.ReplaceKnowledge(ctx, s.project.ID, allMaterials, nodes, claims, edges, revision); err != nil {
		return IngestResult{}, err
	}
	result.EntityCount = len(nodes)
	result.RelationCount = len(edges)
	return result, nil
}

func (s *Service) Models(ctx context.Context) ([]ollama.Model, error) {
	return s.ollama.Models(ctx)
}

func nodeLocation(node graph.Node) string {
	if node.MaterialURI == "" {
		return ""
	}
	if node.Locator == "" {
		return node.MaterialURI
	}
	return node.MaterialURI + "#" + node.Locator
}
