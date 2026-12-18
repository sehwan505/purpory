package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sehwan505/purpory/internal/memory"
)

func TestUniversalLogicalRelationsInGetAndQuery(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "logic.db"), "demo")

	baseVal := "Assume interest rates stay at 5.0 percent."
	derivedVal := "Valuation target is 100 based on interest rate assumption."
	counterVal := "Rates may cut to 3.5 percent if inflation cools."
	oldVal := "Legacy architecture uses polling every 60 seconds."
	newVal := "New architecture uses push webhooks instead of polling."

	if _, err := service.RememberWithOptions(ctx, "macro.rates", memory.Note, &baseVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "thesis.target", memory.Decision, &derivedVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "risk.rates", memory.Note, &counterVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "arch.v1", memory.Decision, &oldVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "arch.v2", memory.Decision, &newVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}

	if _, err := service.Link(ctx, "thesis.target", "macro.rates", memory.RelationDependsOn); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "thesis.target", "risk.rates", memory.RelationContradicts); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "arch.v2", "arch.v1", memory.RelationSupersedes); err != nil {
		t.Fatal(err)
	}

	// Initially macro.rates is not newer than thesis.target.
	beforeGet, err := service.Get(ctx, "thesis.target")
	if err != nil {
		t.Fatal(err)
	}
	if beforeGet.PrerequisiteUpdated || len(beforeGet.StaleDependencies) != 0 {
		t.Fatalf("unexpected stale dependency before update: %#v", beforeGet)
	}

	// Advance prerequisite timestamp strictly past thesis.target.
	time.Sleep(1100 * time.Millisecond)
	updatedBase := "Interest rates dropped to 4.25 percent."
	if _, err := service.RememberWithOptions(ctx, "macro.rates", memory.Note, &updatedBase, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}

	// 1. depends_on: Get(A) and Query detect prerequisiteUpdated + staleDependencies.
	gotTarget, err := service.Get(ctx, "thesis.target")
	if err != nil {
		t.Fatal(err)
	}
	if !gotTarget.PrerequisiteUpdated || len(gotTarget.StaleDependencies) != 1 || gotTarget.StaleDependencies[0] != "macro.rates" {
		t.Fatalf("depends_on staleness missing in Get: %#v", gotTarget)
	}

	// 2. contradicts: symmetric in Get(A) and Get(B).
	if len(gotTarget.Contradictions) != 1 || gotTarget.Contradictions[0].Key != "risk.rates" || gotTarget.Contradictions[0].Status != memory.StatusVerified {
		t.Fatalf("contradictions missing on source side: %#v", gotTarget.Contradictions)
	}
	gotRisk, err := service.Get(ctx, "risk.rates")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotRisk.Contradictions) != 1 || gotRisk.Contradictions[0].Key != "thesis.target" || gotRisk.Contradictions[0].Kind != memory.Decision {
		t.Fatalf("contradictions not symmetric on target side: %#v", gotRisk.Contradictions)
	}

	// Query surfaces prerequisiteUpdated and contradictions on thesis.target.
	qTarget, err := service.Query(ctx, "Valuation target", 5)
	if err != nil || len(qTarget.Matches) == 0 {
		t.Fatalf("query failed: %#v %v", qTarget, err)
	}
	var targetMatch *QueryMatch
	for index := range qTarget.Matches {
		if qTarget.Matches[index].Key == "thesis.target" {
			targetMatch = &qTarget.Matches[index]
			break
		}
	}
	if targetMatch == nil || !targetMatch.PrerequisiteUpdated || len(targetMatch.StaleDependencies) != 1 || targetMatch.StaleDependencies[0] != "macro.rates" {
		t.Fatalf("depends_on staleness missing in Query: %#v", targetMatch)
	}
	if len(targetMatch.Contradictions) != 1 || targetMatch.Contradictions[0].Key != "risk.rates" {
		t.Fatalf("contradictions missing in Query: %#v", targetMatch)
	}

	// Confirming thesis.target refreshes updated_at and clears prerequisiteUpdated.
	if ok, err := service.ConfirmMemory(ctx, "thesis.target"); err != nil || !ok {
		t.Fatalf("confirm failed: %v %v", ok, err)
	}
	refreshedTarget, err := service.Get(ctx, "thesis.target")
	if err != nil || refreshedTarget.PrerequisiteUpdated {
		t.Fatalf("prerequisiteUpdated should clear after confirm: %#v %v", refreshedTarget, err)
	}

	// 3. supersedes: Get(arch.v1) shows supersededBy=["arch.v2"]; Query demotes arch.v1 below arch.v2.
	gotOld, err := service.Get(ctx, "arch.v1")
	if err != nil || len(gotOld.SupersededBy) != 1 || gotOld.SupersededBy[0] != "arch.v2" {
		t.Fatalf("supersededBy missing in Get: %#v %v", gotOld, err)
	}
	qArch, err := service.Query(ctx, "polling architecture", 5)
	if err != nil || len(qArch.Matches) < 2 {
		t.Fatalf("supersedes query failed: %#v %v", qArch, err)
	}
	if qArch.Matches[0].Key != "arch.v2" {
		t.Fatalf("superseding memory did not rank first: got %q before %q", qArch.Matches[0].Key, qArch.Matches[1].Key)
	}
	var oldMatch *QueryMatch
	for index := range qArch.Matches {
		if qArch.Matches[index].Key == "arch.v1" {
			oldMatch = &qArch.Matches[index]
			break
		}
	}
	if oldMatch == nil || len(oldMatch.SupersededBy) != 1 || oldMatch.SupersededBy[0] != "arch.v2" {
		t.Fatalf("supersededBy missing in Query match: %#v", oldMatch)
	}
}

func TestQueryFiltersAndPinnedBoost(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "filters.db"), "demo")

	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "guide.md"), []byte("# Liquidity\nLiquidity planning document for ingested search.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ingest(ctx, docsDir); err != nil {
		t.Fatal(err)
	}

	draftDecision := "Liquidity policy draft review."
	verifiedDecision := "Liquidity buffer decision must hold 12 months."
	verifiedNote := "Liquidity note on treasury bills."
	pinnedOther := "Liquidity constraint pinned core rule."

	if _, err := service.RememberWithOptions(ctx, "finance.draft", memory.Decision, &draftDecision, nil, RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "finance.buffer", memory.Decision, &verifiedDecision, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "finance.bills", memory.Note, &verifiedNote, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "ops.pinned", memory.Note, &pinnedOther, nil, RememberOptions{Pin: true, Verified: true}); err != nil {
		t.Fatal(err)
	}

	// --scope memory excludes ingested docs.
	memOnly, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Limit: 10, Scope: "memory"})
	if err != nil || len(memOnly.Matches) == 0 {
		t.Fatalf("memory scope failed: %#v %v", memOnly, err)
	}
	for _, match := range memOnly.Matches {
		if match.Key == "" {
			t.Fatalf("ingested node leaked into memory scope: %#v", match)
		}
	}

	// Pinned memory receives boost and ranks first among equal-term matches.
	if memOnly.Matches[0].Key != "ops.pinned" || !memOnly.Matches[0].Pinned {
		t.Fatalf("pinned memory did not rank first: %#v", memOnly.Matches[0])
	}

	// --scope ingested returns only ingested docs (even though ops.pinned is pinned).
	ingestedOnly, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Limit: 10, Scope: "ingested"})
	if err != nil || len(ingestedOnly.Matches) == 0 {
		t.Fatalf("ingested scope failed: %#v %v", ingestedOnly, err)
	}
	for _, match := range ingestedOnly.Matches {
		if match.Key != "" {
			t.Fatalf("durable memory leaked into ingested scope: %#v", match)
		}
	}

	// Combined --scope memory --kind decision --prefix finance --verified-only returns only finance.buffer.
	strict, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{
		Limit:        10,
		Scope:        "memory",
		Kind:         "decision",
		Prefix:       "finance",
		VerifiedOnly: true,
	})
	if err != nil || len(strict.Matches) != 1 || strict.Matches[0].Key != "finance.buffer" {
		t.Fatalf("combined filter mismatch: %#v %v", strict.Matches, err)
	}

	// Invalid scope/kind rejected.
	if _, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Scope: "bogus"}); err == nil {
		t.Fatal("invalid scope accepted")
	}
	if _, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Kind: "bogus"}); err == nil {
		t.Fatal("invalid kind accepted")
	}
}

func TestBriefMemoriesOrderAndTruncation(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "brief.db"), "demo")

	longText := strings.Repeat("word ", 40)
	noteVal := "Regular note."
	decVal := "Important decision."
	pinNoteVal := "Pinned note comes before unpinned decision."
	pinDecVal := "Pinned decision comes first."

	if _, err := service.RememberWithOptions(ctx, "z.note", memory.Note, &noteVal, nil, RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "a.decision", memory.Decision, &decVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "m.pinned-note", memory.Note, &pinNoteVal, nil, RememberOptions{Pin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "b.pinned-decision", memory.Decision, &pinDecVal, nil, RememberOptions{Pin: true, Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "z.long", memory.Note, &longText, nil, RememberOptions{}); err != nil {
		t.Fatal(err)
	}

	brief, err := service.BriefMemories(ctx, "")
	if err != nil || len(brief) != 5 {
		t.Fatalf("brief memories failed: %#v %v", brief, err)
	}
	if brief[0].Key != "b.pinned-decision" || brief[1].Key != "m.pinned-note" || brief[2].Key != "a.decision" {
		t.Fatalf("brief ordering unexpected: %#v", brief)
	}
	for _, item := range brief {
		if item.Key == "z.long" && len([]rune(item.Summary)) > briefSummaryMaxRunes+1 {
			t.Fatalf("long summary was not truncated: %q", item.Summary)
		}
	}
}

func TestRememberSimilarKeysHint(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "similar.db"), "demo")

	v1 := "Free cash flow margin durability and pricing power."
	v2 := "Operating cash flow margin conversion benchmark."
	v3 := "Unrelated kitchen grocery shopping reminder."

	first, err := service.Remember(ctx, "thesis.moat.margin", memory.Decision, &v1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.SimilarKeys) != 0 {
		t.Fatalf("first memory should have no similarKeys: %#v", first.SimilarKeys)
	}
	second, err := service.Remember(ctx, "thesis.moat.cashflow", memory.Decision, &v2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.SimilarKeys) == 0 || second.SimilarKeys[0] != "thesis.moat.margin" {
		t.Fatalf("expected thesis.moat.margin in similarKeys: %#v", second.SimilarKeys)
	}
	third, err := service.Remember(ctx, "personal.groceries", memory.Note, &v3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.SimilarKeys) != 0 {
		t.Fatalf("unrelated memory got noisy similarKeys: %#v", third.SimilarKeys)
	}
}
