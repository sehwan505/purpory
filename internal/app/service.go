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

const Version = "0.1.0"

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
	Draft    bool
	Force    bool
}

type QueryOptions struct {
	Limit        int
	Scope        string
	Kind         string
	Prefix       string
	VerifiedOnly bool
}

type QueryResult struct {
	Matches []QueryMatch `json:"matches"`
	Paths   []string     `json:"paths,omitempty"`
}

type QueryMatch struct {
	Key                 string          `json:"key,omitempty"`
	Kind                string          `json:"kind"`
	Label               string          `json:"label"`
	Value               string          `json:"value,omitempty"`
	Source              string          `json:"source,omitempty"`
	Pinned              bool            `json:"pinned,omitempty"`
	Status              memory.Status   `json:"status,omitempty"`
	UpdatedAt           string          `json:"updatedAt,omitempty"`
	PrerequisiteUpdated bool            `json:"prerequisiteUpdated,omitempty"`
	StaleDependencies   []string        `json:"staleDependencies,omitempty"`
	Contradictions      []Contradiction `json:"contradictions,omitempty"`
	SupersededBy        []string        `json:"supersededBy,omitempty"`
	Node                graph.Node      `json:"node"`
	Signals             []QuerySignal   `json:"signals"`
}

type QuerySignal struct {
	Kind  string  `json:"kind"`
	Score float64 `json:"score,omitempty"`
}

type GetResult struct {
	Memory              *memory.Memory  `json:"memory,omitempty"`
	Links               []memory.Link   `json:"links,omitempty"`
	PrerequisiteUpdated bool            `json:"prerequisiteUpdated,omitempty"`
	StaleDependencies   []string        `json:"staleDependencies,omitempty"`
	Contradictions      []Contradiction `json:"contradictions,omitempty"`
	SupersededBy        []string        `json:"supersededBy,omitempty"`
	Node                *graph.Node     `json:"node,omitempty"`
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
	if opts.Verified && opts.Draft {
		return store.SaveResult{}, errors.New("remember: --verified and --draft cannot be combined")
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
	} else if opts.Draft {
		saveOpts.StatusSet = true
		saveOpts.Status = memory.StatusDraft
	}
	if value == nil && source == nil && (saveOpts.PinSet || saveOpts.StatusSet) {
		return s.store.UpdateMemoryMetadata(ctx, s.project.ID, key, saveOpts)
	}
	entry, err := memory.New(s.project.ID, key, kind, value, source)
	if err != nil {
		return store.SaveResult{}, err
	}
	result, err := s.store.SaveMemoryWithOptions(ctx, entry, saveOpts)
	if err != nil {
		return store.SaveResult{}, err
	}
	if err := s.syncNodeEmbeddings(ctx, []string{memoryNodeID(entry)}); err != nil {
		return result, err
	}
	similar, err := s.findSimilarKeys(ctx, entry)
	if err != nil {
		return result, err
	}
	result.SimilarKeys = similar
	return result, nil
}

func (s *Service) Memories(ctx context.Context, prefix string) ([]memory.Memory, error) {
	return s.store.Memories(ctx, s.project.ID, strings.TrimSpace(prefix))
}

func (s *Service) BriefMemories(ctx context.Context, prefix string) ([]BriefMemory, error) {
	memories, err := s.store.Memories(ctx, s.project.ID, strings.TrimSpace(prefix))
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

func (s *Service) ConfirmMemory(ctx context.Context, key string) (bool, error) {
	return s.store.ConfirmMemory(ctx, s.project.ID, key)
}

func (s *Service) MemoryBatch(ctx context.Context, changes []memory.BatchChange, apply bool) (memory.BatchResult, error) {
	return s.MemoryBatchWithForce(ctx, changes, apply, false)
}

func (s *Service) MemoryBatchWithForce(ctx context.Context, changes []memory.BatchChange, apply, force bool) (memory.BatchResult, error) {
	result, err := s.store.PreviewMemoryBatchWithForce(ctx, s.project.ID, changes, apply, force)
	if err != nil || !result.Applied {
		return result, err
	}
	var nodeIDs []string
	for _, change := range result.Changes {
		entry, loadErr := s.store.Memory(ctx, s.project.ID, change.Key)
		if loadErr != nil {
			return result, loadErr
		}
		nodeIDs = append(nodeIDs, memoryNodeID(entry))
	}
	if err := s.syncNodeEmbeddings(ctx, nodeIDs); err != nil {
		return result, err
	}
	return result, nil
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
	key = strings.TrimSpace(key)
	if key == "" {
		return GetResult{}, errors.New("get memory: key is required")
	}
	entry, err := s.store.Memory(ctx, s.project.ID, key)
	if err == nil {
		return s.buildMemoryGetResult(ctx, entry, nil)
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
		return s.buildMemoryGetResult(ctx, entry, contextGraph.memoryByKey)
	}
	return GetResult{Node: &node}, nil
}

func (s *Service) buildMemoryGetResult(ctx context.Context, entry memory.Memory, cached map[string]memory.Memory) (GetResult, error) {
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
	return GetResult{
		Memory:              &entry,
		Links:               links,
		PrerequisiteUpdated: logic.PrerequisiteUpdated,
		StaleDependencies:   logic.StaleDependencies,
		Contradictions:      logic.Contradictions,
		SupersededBy:        logic.SupersededBy,
	}, nil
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
	scope := strings.TrimSpace(opts.Scope)
	if scope == "" {
		scope = "all"
	}
	if scope != "all" && scope != "memory" && scope != "ingested" {
		return QueryResult{}, fmt.Errorf("query context: unsupported scope %q (want all, memory, or ingested)", scope)
	}
	kindFilter := memory.Kind(strings.TrimSpace(opts.Kind))
	if kindFilter != "" && kindFilter != memory.Note && kindFilter != memory.Decision && kindFilter != memory.Reference {
		return QueryResult{}, fmt.Errorf("query context: unsupported kind %q (want note, decision, or reference)", opts.Kind)
	}
	prefixFilter := strings.TrimSuffix(strings.TrimSpace(opts.Prefix), ".")
	memoryOnlyFilters := kindFilter != "" || prefixFilter != "" || opts.VerifiedOnly
	if scope == "ingested" && memoryOnlyFilters {
		return QueryResult{Matches: []QueryMatch{}}, nil
	}
	effectiveScope := scope
	if effectiveScope == "all" && memoryOnlyFilters {
		effectiveScope = "memory"
	}

	contextGraph, err := s.contextGraph(ctx)
	if err != nil {
		return QueryResult{}, err
	}
	allowNode := func(node graph.Node) bool {
		entry, isMemory := contextGraph.memoryByNode[node.ID]
		if scope == "memory" && !isMemory {
			return false
		}
		if scope == "ingested" && isMemory {
			return false
		}
		if memoryOnlyFilters {
			if !isMemory {
				return false
			}
			if kindFilter != "" && entry.Kind != kindFilter {
				return false
			}
			if prefixFilter != "" && !matchesKeyPrefix(entry.Key, prefixFilter) {
				return false
			}
			if opts.VerifiedOnly && entry.Status != memory.StatusVerified {
				return false
			}
		}
		return true
	}

	seedLimit := max(limit, 16)
	ftsIDs, err := s.store.SearchFTSFiltered(ctx, s.project.ID, query, max(seedLimit*2, 32), store.FTSFilter{
		Scope:        effectiveScope,
		Kind:         kindFilter,
		Prefix:       prefixFilter,
		VerifiedOnly: opts.VerifiedOnly,
	})
	if err != nil {
		return QueryResult{}, err
	}
	semanticNodes := contextGraph.nodes
	if effectiveScope != "all" || memoryOnlyFilters {
		semanticNodes = make([]graph.Node, 0, len(contextGraph.nodes))
		for _, node := range contextGraph.nodes {
			if allowNode(node) {
				semanticNodes = append(semanticNodes, node)
			}
		}
	}
	semantic, err := s.semanticMatches(ctx, query, semanticNodes, min(limit, 8))
	if err != nil {
		return QueryResult{}, err
	}
	exactIDs := contextGraph.seedsFiltered(query, allowNode)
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
		if !allowNode(node) {
			continue
		}
		entry, isMemory := contextGraph.memoryByNode[node.ID]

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
			logic := analyzeMemoryLogic(entry, linksByKey[entry.Key], opts.VerifiedOnly, lookupMemory)
			match.PrerequisiteUpdated = logic.PrerequisiteUpdated
			match.StaleDependencies = logic.StaleDependencies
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
	return QueryResult{Matches: matches, Paths: contextGraph.branchesFiltered(query, limit, allowNode)}, nil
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
