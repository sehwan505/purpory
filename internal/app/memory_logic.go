package app

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/sehwan505/purpory/internal/memory"
)

const (
	briefSummaryMaxRunes     = 100
	contradictionMaxRunes    = 120
	pinnedRankMultiplier     = 3.0
	supersededRankMultiplier = 0.15
	similarKeyMinScore       = 0.40
	similarKeyMaxCount       = 3
)

type Contradiction struct {
	Key     string        `json:"key"`
	Kind    memory.Kind   `json:"kind"`
	Summary string        `json:"summary"`
	Status  memory.Status `json:"status"`
}

type BriefMemory struct {
	Key       string        `json:"key"`
	Kind      memory.Kind   `json:"kind"`
	Pinned    bool          `json:"pinned"`
	Status    memory.Status `json:"status"`
	UpdatedAt string        `json:"updatedAt"`
	Summary   string        `json:"summary,omitempty"`
	Source    string        `json:"source,omitempty"`
}

type memoryLogic struct {
	PrerequisiteUpdated  bool
	StaleDependencies    []string
	Contradictions       []Contradiction
	SupersededBy         []string
	SupersededForRanking bool
}

func analyzeMemoryLogic(entry memory.Memory, links []memory.Link, verifiedOnly bool, lookup func(key string) (memory.Memory, bool)) memoryLogic {
	staleSet := map[string]bool{}
	contradictSet := map[string]bool{}
	supersededSet := map[string]bool{}
	supersededForRanking := false

	for _, link := range links {
		switch link.Relation {
		case memory.RelationDependsOn:
			if link.FromKey == entry.Key {
				if dep, ok := lookup(link.ToKey); ok && isPrerequisiteNewer(dep, entry) {
					staleSet[dep.Key] = true
				}
			}
		case memory.RelationContradicts:
			if link.FromKey == entry.Key {
				contradictSet[link.ToKey] = true
			} else if link.ToKey == entry.Key {
				contradictSet[link.FromKey] = true
			}
		case memory.RelationSupersedes:
			if link.ToKey == entry.Key {
				replacement, ok := lookup(link.FromKey)
				if !ok {
					continue
				}
				if verifiedOnly && replacement.Status != memory.StatusVerified {
					continue
				}
				supersededSet[replacement.Key] = true
				if entry.Status != memory.StatusVerified || replacement.Status == memory.StatusVerified {
					supersededForRanking = true
				}
			}
		}
	}

	var result memoryLogic
	if len(staleSet) > 0 {
		result.StaleDependencies = sortedKeys(staleSet)
		result.PrerequisiteUpdated = true
	}
	if len(contradictSet) > 0 {
		keys := sortedKeys(contradictSet)
		result.Contradictions = make([]Contradiction, 0, len(keys))
		for _, key := range keys {
			other, ok := lookup(key)
			if !ok {
				continue
			}
			result.Contradictions = append(result.Contradictions, Contradiction{
				Key:     other.Key,
				Kind:    other.Kind,
				Summary: summarizeMemory(other, contradictionMaxRunes),
				Status:  other.Status,
			})
		}
	}
	if len(supersededSet) > 0 {
		result.SupersededBy = sortedKeys(supersededSet)
		result.SupersededForRanking = supersededForRanking
	}
	return result
}

func isPrerequisiteNewer(dep, entry memory.Memory) bool {
	if dep.UpdatedSeq > 0 || entry.UpdatedSeq > 0 {
		return dep.UpdatedSeq > entry.UpdatedSeq
	}
	return isTimestampNewer(dep.UpdatedAt, entry.UpdatedAt)
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func isTimestampNewer(candidate, baseline string) bool {
	left, errLeft := time.Parse(time.RFC3339, candidate)
	right, errRight := time.Parse(time.RFC3339, baseline)
	if errLeft == nil && errRight == nil {
		return left.After(right)
	}
	return candidate > baseline
}

func summarizeMemory(entry memory.Memory, maxRunes int) string {
	raw := ""
	if entry.Value != nil {
		raw = *entry.Value
	} else if entry.Source != nil {
		raw = *entry.Source
	}
	clean := strings.Join(strings.Fields(raw), " ")
	runes := []rune(clean)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return clean
}

func matchesKeyPrefix(key, prefix string) bool {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), ".")
	if prefix == "" {
		return true
	}
	return key == prefix || strings.HasPrefix(key, prefix+".")
}

func (s *Service) findSimilarKeys(ctx context.Context, entry memory.Memory) ([]string, error) {
	ftsQuery := strings.Join(memorySearchParts(entry), " ")
	ftsIDs, err := s.store.SearchFTSScoped(ctx, s.project.ID, ftsQuery, 13, "memory")
	if err != nil {
		return nil, err
	}
	selfID := memoryNodeID(entry)
	ftsRank := make(map[string]int, len(ftsIDs))
	ftsKeys := make([]string, 0, len(ftsIDs))
	rank := 0
	for _, id := range ftsIDs {
		if id == selfID {
			continue
		}
		ftsRank[id] = rank
		rank++
		if _, key, ok := strings.Cut(id, ":"); ok && key != "" && key != entry.Key {
			ftsKeys = append(ftsKeys, key)
		}
	}

	entryParent, entryRoot := keyHierarchy(entry.Key)
	prefixScope := entryRoot
	if prefixScope == "" {
		prefixScope = entry.Key
	}

	candidateMap := make(map[string]memory.Memory, len(ftsKeys))
	if len(ftsKeys) > 0 {
		ftsMemories, err := s.store.MemoriesByKeys(ctx, s.project.ID, ftsKeys)
		if err != nil {
			return nil, err
		}
		for _, other := range ftsMemories {
			if other.Key != entry.Key {
				candidateMap[other.Key] = other
			}
		}
	}
	prefixMemories, err := s.store.Memories(ctx, s.project.ID, prefixScope)
	if err != nil {
		return nil, err
	}
	for _, other := range prefixMemories {
		if other.Key != entry.Key {
			candidateMap[other.Key] = other
		}
	}
	if len(candidateMap) == 0 {
		return nil, nil
	}

	entryKeyTokens := tokenizeSet(entry.Key)
	entryTextTokens := tokenizeSet(ftsQuery)

	type scoredKey struct {
		key   string
		score float64
	}
	candidates := make([]scoredKey, 0, len(candidateMap))
	for _, other := range candidateMap {
		var score float64
		otherParent, otherRoot := keyHierarchy(other.Key)
		if entryParent != "" && entryParent == otherParent {
			score += 0.35
		} else if entryRoot != "" && entryRoot == otherRoot && (strings.Contains(entry.Key, ".") || strings.Contains(other.Key, ".")) {
			score += 0.15
		}
		score += 0.60 * jaccard(entryKeyTokens, tokenizeSet(other.Key))
		if ftsPos, ok := ftsRank[memoryNodeID(other)]; ok {
			score += 0.40 / float64(ftsPos+1)
		}
		otherText := strings.Join(memorySearchParts(other), " ")
		score += 0.40 * jaccard(entryTextTokens, tokenizeSet(otherText))
		if score >= similarKeyMinScore {
			candidates = append(candidates, scoredKey{key: other.Key, score: score})
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].key < candidates[j].key
	})
	if len(candidates) > similarKeyMaxCount {
		candidates = candidates[:similarKeyMaxCount]
	}
	result := make([]string, len(candidates))
	for index, item := range candidates {
		result[index] = item.key
	}
	return result, nil
}

func memorySearchParts(entry memory.Memory) []string {
	parts := []string{strings.ReplaceAll(entry.Key, ".", " ")}
	if entry.Value != nil {
		parts = append(parts, *entry.Value)
	}
	if entry.Source != nil {
		parts = append(parts, *entry.Source)
	}
	return parts
}

func keyHierarchy(key string) (parent, root string) {
	if firstDot := strings.IndexByte(key, '.'); firstDot > 0 {
		root = key[:firstDot]
	}
	if lastDot := strings.LastIndexByte(key, '.'); lastDot > 0 {
		parent = key[:lastDot]
		if parent == root {
			parent = ""
		}
	}
	return parent, root
}

func tokenizeSet(text string) map[string]bool {
	tokens := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	set := make(map[string]bool, len(tokens))
	for _, token := range tokens {
		if len([]rune(token)) < 2 {
			continue
		}
		set[token] = true
	}
	return set
}

func jaccard(left, right map[string]bool) float64 {
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	intersection := 0
	for token := range left {
		if right[token] {
			intersection++
		}
	}
	if intersection == 0 {
		return 0
	}
	union := len(left) + len(right) - intersection
	return float64(intersection) / float64(union)
}
