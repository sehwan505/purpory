package cli

import (
	"fmt"
	"strconv"
	"strings"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/memory"
)

const (
	defaultQueryLimit    = 5
	maximumQueryLimit    = 20
	queryCharacterBudget = 8_000
	getCharacterBudget   = 12_000
)

func renderQuery(result product.QueryResult, limit int) string {
	var warnings []string
	if result.Meta != nil && (result.Meta.Degraded || len(result.Meta.Warnings) > 0) {
		if len(result.Meta.Warnings) > 0 {
			for _, warning := range result.Meta.Warnings {
				warnings = append(warnings, "warning: "+oneLine(warning))
			}
		} else {
			warnings = append(warnings, "warning: semantic search degraded; fell back to lexical retrieval")
		}
	}
	if len(result.Matches) == 0 {
		if len(warnings) > 0 {
			return strings.Join(append(warnings, "No matching memories found."), "\n")
		}
		return "No matching memories found."
	}
	lines := make([]string, 0, len(warnings)+len(result.Matches)*6+2)
	if len(warnings) > 0 {
		lines = append(lines, warnings...)
		lines = append(lines, "")
	}
	for index, match := range result.Matches {
		if index == limit {
			break
		}
		if index > 0 {
			lines = append(lines, "")
		}
		title := match.Key
		if title == "" {
			title = match.Label
		}
		signals := make([]string, 0, len(match.Signals))
		for _, signal := range match.Signals {
			label := signal.Kind
			if signal.Score != 0 {
				label += " " + strconv.FormatFloat(signal.Score, 'f', 3, 64)
			}
			signals = append(signals, label)
		}
		tags := []string{"[" + match.Kind + "]"}
		if match.Pinned {
			tags = append(tags, "[pinned]")
		}
		if match.Status != "" {
			tags = append(tags, "["+string(match.Status)+"]")
		}
		meta := strings.Join(signals, ", ")
		if match.UpdatedAt != "" {
			meta = "updated: " + match.UpdatedAt + "; " + meta
		}
		lines = append(lines, fmt.Sprintf("%d. %s %s (%s)", index+1, oneLine(title), strings.Join(tags, " "), meta))
		if match.Value != "" {
			lines = append(lines, "   "+snippet(match.Value, 320))
		}
		if match.Source != "" {
			lines = append(lines, "   source: "+oneLine(match.Source))
		}
		if len(match.SupersededBy) > 0 {
			lines = append(lines, "   superseded by: "+strings.Join(match.SupersededBy, ", "))
		}
		for _, contradiction := range match.Contradictions {
			line := fmt.Sprintf("   contradicts: %s [%s] [%s]", contradiction.Key, contradiction.Kind, contradiction.Status)
			if contradiction.UpdatedAt != "" {
				line += " (" + contradiction.UpdatedAt + ")"
			}
			if contradiction.Summary != "" {
				line += " - " + contradiction.Summary
			}
			if contradiction.Source != "" {
				line += " [source: " + oneLine(contradiction.Source) + "]"
			}
			lines = append(lines, line)
		}
	}
	return fitOutput(strings.Join(lines, "\n"), queryCharacterBudget)
}

func renderGet(result product.GetResult) string {
	var lines []string
	if result.Memory != nil {
		item := result.Memory
		tags := []string{"[" + string(item.Kind) + "]"}
		if item.Pinned {
			tags = append(tags, "[pinned]")
		}
		if item.Status != "" {
			tags = append(tags, "["+string(item.Status)+"]")
		}
		lines = append(lines, fmt.Sprintf("%s %s", item.Key, strings.Join(tags, " ")))
		if item.UpdatedAt != "" {
			lines = append(lines, "updated: "+item.UpdatedAt)
		}
		if item.Value != nil {
			lines = append(lines, "value: "+*item.Value)
		}
		if item.Source != nil {
			lines = append(lines, "source: "+*item.Source)
		}
		if len(result.SupersededBy) > 0 {
			lines = append(lines, "superseded by: "+strings.Join(result.SupersededBy, ", "))
		}
		if len(result.Contradictions) > 0 {
			lines = append(lines, "contradictions:")
			for _, contradiction := range result.Contradictions {
				line := fmt.Sprintf("  - %s [%s] [%s]", contradiction.Key, contradiction.Kind, contradiction.Status)
				if contradiction.UpdatedAt != "" {
					line += " (" + contradiction.UpdatedAt + ")"
				}
				if contradiction.Summary != "" {
					line += ": " + contradiction.Summary
				}
				if contradiction.Source != "" {
					line += " [source: " + oneLine(contradiction.Source) + "]"
				}
				lines = append(lines, line)
			}
		}
		if len(result.Links) > 0 {
			lines = append(lines, "links:")
			for _, link := range result.Links {
				lines = append(lines, fmt.Sprintf("  - %s --%s--> %s", link.FromKey, link.Relation, link.ToKey))
			}
		}
		if len(result.Lineage) > 0 {
			lines = append(lines, "lineage:")
			for _, item := range result.Lineage {
				itemTags := []string{"[" + string(item.Kind) + "]"}
				if item.Pinned {
					itemTags = append(itemTags, "[pinned]")
				}
				if item.Status != "" {
					itemTags = append(itemTags, "["+string(item.Status)+"]")
				}
				line := fmt.Sprintf("  - [depth %d] %s %s (via %s from %s)", item.Depth, item.Key, strings.Join(itemTags, " "), item.ViaRelation, item.FromKey)
				if item.Summary != "" {
					line += ": " + item.Summary
				}
				if item.Source != "" {
					line += " [source: " + oneLine(item.Source) + "]"
				}
				lines = append(lines, line)
			}
		}
		return fitOutput(strings.Join(lines, "\n"), getCharacterBudget)
	}
	if result.Node != nil {
		node := result.Node
		lines = append(lines, fmt.Sprintf("%s [%s]", oneLine(node.Label), node.Kind))
		if node.MaterialURI != "" {
			location := node.MaterialURI
			if node.Locator != "" {
				location += "#" + node.Locator
			}
			lines = append(lines, "source: "+oneLine(location))
		}
		if node.Content != "" {
			lines = append(lines, "content:\n"+node.Content)
		}
		return fitOutput(strings.Join(lines, "\n"), getCharacterBudget)
	}
	return ""
}

func renderBriefMemories(items []product.BriefMemory) string {
	if len(items) == 0 {
		return "No memories found."
	}
	lines := make([]string, 0, len(items))
	for _, item := range items {
		tags := []string{"[" + string(item.Kind) + "]"}
		if item.Pinned {
			tags = append(tags, "[pinned]")
		}
		if item.Status != "" {
			tags = append(tags, "["+string(item.Status)+"]")
		}
		date := item.UpdatedAt
		if len(date) >= 10 {
			date = date[:10]
		}
		line := fmt.Sprintf("%s %s (%s)", item.Key, strings.Join(tags, " "), date)
		if item.Summary != "" {
			line += " " + item.Summary
		}
		lines = append(lines, line)
	}
	return fitOutput(strings.Join(lines, "\n"), getCharacterBudget)
}

func renderLinks(links []memory.Link) string {
	if len(links) == 0 {
		return "No links."
	}
	lines := make([]string, 0, len(links))
	for _, link := range links {
		lines = append(lines, fmt.Sprintf("%s --%s--> %s", link.FromKey, link.Relation, link.ToKey))
	}
	return strings.Join(lines, "\n")
}

func oneLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func snippet(value string, limit int) string {
	clean := oneLine(value)
	runes := []rune(clean)
	if len(runes) <= limit {
		return clean
	}
	return string(runes[:limit]) + "…"
}

func fitOutput(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	suffix := []rune("\n[truncated; use --json for the full result]")
	return string(runes[:limit-len(suffix)]) + string(suffix)
}
