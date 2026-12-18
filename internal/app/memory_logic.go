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
	PrerequisiteUpdated bool
	StaleDependencies   []string
	Contradictions      []Contradiction
	SupersededBy        []string
}

func analyzeMemoryLogic(entry memory.Memory, links []memory.Link, lookup func(key string) (memory.Memory, bool)) memoryLogic {
	staleSet := map[string]bool{}
	contradictSet := map[string]bool{}
	supersededSet := map[string]bool{}

	for _, link := range links {
		switch link.Relation {
		case memory.RelationDependsOn:
			if link.FromKey == entry.Key {
				if dep, ok := lookup(link.ToKey); ok && isTimestampNewer(dep.UpdatedAt, entry.UpdatedAt) {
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
				supersededSet[link.FromKey] = true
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
	}
	return result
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
	memories, err := s.store.Memories(ctx, s.project.ID, "")
	if err != nil || len(memories) <= 1 {
		return nil, err
	}
	ftsQuery := strings.Join(memorySearchParts(entry), " ")
	ftsIDs, err := s.store.SearchFTSScoped(ctx, s.project.ID, ftsQuery, 12, "memory")
	if err != nil {
		return nil, err
	}
	ftsRank := make(map[string]int, len(ftsIDs))
	for index, id := range ftsIDs {
		ftsRank[id] = index
	}
	entryKeyTokens := tokenizeSet(entry.Key)
	entryTextTokens := tokenizeSet(ftsQuery)
	entryParent, entryRoot := keyHierarchy(entry.Key)

	type scoredKey struct {
		key   string
		score float64
	}
	candidates := make([]scoredKey, 0, len(memories)-1)
	for _, other := range memories {
		if other.Key == entry.Key {
			continue
		}
		var score float64
		otherParent, otherRoot := keyHierarchy(other.Key)
		if entryParent != "" && entryParent == otherParent {
			score += 0.35
		} else if entryRoot != "" && entryRoot == otherRoot && (strings.Contains(entry.Key, ".") || strings.Contains(other.Key, ".")) {
			score += 0.15
		}
		score += 0.60 * jaccard(entryKeyTokens, tokenizeSet(other.Key))
		if rank, ok := ftsRank[memoryNodeID(other)]; ok {
			score += 0.40 / float64(rank+1)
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
