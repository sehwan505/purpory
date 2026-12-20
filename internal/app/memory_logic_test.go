package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

	if _, err := service.Link(ctx, "thesis.target", "macro.rates", "depends_on"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "thesis.target", "risk.rates", memory.RelationContradicts); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "arch.v2", "arch.v1", memory.RelationSupersedes); err != nil {
		t.Fatal(err)
	}

	// 1. depends_on behaves as a standard link (preserved in Get.Links).
	gotTarget, err := service.Get(ctx, "thesis.target")
	if err != nil {
		t.Fatal(err)
	}
	hasDependsLink := false
	for _, link := range gotTarget.Links {
		if link.FromKey == "thesis.target" && link.ToKey == "macro.rates" && link.Relation == "depends_on" {
			hasDependsLink = true
		}
	}
	if !hasDependsLink {
		t.Fatalf("depends_on link missing in Get: %#v", gotTarget.Links)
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

	// Query surfaces contradictions on thesis.target.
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
	if targetMatch == nil || len(targetMatch.Contradictions) != 1 || targetMatch.Contradictions[0].Key != "risk.rates" {
		t.Fatalf("contradictions missing in Query: %#v", targetMatch)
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

	// Default query returns both memories and ingested docs, and pinned memory outranks unpinned memories.
	allRes, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Limit: 10})
	if err != nil || len(allRes.Matches) < 5 {
		t.Fatalf("default query failed: %#v %v", allRes, err)
	}
	hasIngested := false
	firstMemoryKey := ""
	for _, match := range allRes.Matches {
		if match.Key == "" {
			hasIngested = true
		} else if firstMemoryKey == "" {
			firstMemoryKey = match.Key
		}
	}
	if !hasIngested {
		t.Fatalf("ingested doc missing from default query: %#v", allRes.Matches)
	}
	if firstMemoryKey != "ops.pinned" {
		t.Fatalf("pinned memory did not outrank unpinned memories: first memory=%q", firstMemoryKey)
	}

	// --verified returns only verified memories (excludes draft memories and ingested docs).
	verifiedOnly, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{
		Limit:        10,
		VerifiedOnly: true,
	})
	if err != nil || len(verifiedOnly.Matches) != 3 {
		t.Fatalf("verified-only filter mismatch: %#v %v", verifiedOnly.Matches, err)
	}
	if verifiedOnly.Matches[0].Key != "ops.pinned" {
		t.Fatalf("pinned verified memory did not rank first: %#v", verifiedOnly.Matches[0])
	}
	for _, match := range verifiedOnly.Matches {
		if match.Key == "" || match.Status != memory.StatusVerified {
			t.Fatalf("non-verified or ingested node leaked into --verified query: %#v", match)
		}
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

	// Cross-prefix pure FTS match must receive rank=0 after skipping self and still surface.
	f1 := "SQLite write ahead log checkpoint durability interval."
	f2 := "SQLite write ahead log checkpoint durability interval."
	if _, err := service.Remember(ctx, "storage.wal", memory.Note, &f1, nil); err != nil {
		t.Fatal(err)
	}
	cross, err := service.Remember(ctx, "ops.checkpoint", memory.Note, &f2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cross.SimilarKeys) == 0 || cross.SimilarKeys[0] != "storage.wal" {
		t.Fatalf("cross-prefix FTS match missed after self skip: %#v", cross.SimilarKeys)
	}
}

func TestQueryPreFiltersBeforeSeedTruncationAndFiltersPaths(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "prefilter.db"), "demo")

	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "liquidity.md"), []byte("# Liquidity\nLiquidity ingested reference guide.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ingest(ctx, docsDir); err != nil {
		t.Fatal(err)
	}

	// Create 25 draft notes with repeated matching terms so naive post-filtering would drop the verified decision.
	for i := 1; i <= 25; i++ {
		val := fmt.Sprintf("liquidity liquidity liquidity draft note %02d", i)
		if _, err := service.Remember(ctx, fmt.Sprintf("topic.draft-%02d", i), memory.Note, &val, nil); err != nil {
			t.Fatal(err)
		}
	}
	verifiedVal := "Target liquidity reserve decision."
	if _, err := service.RememberWithOptions(ctx, "topic.verified", memory.Decision, &verifiedVal, nil, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}

	// Pre-filtering by --verified must find topic.verified without truncation and keep draft/ingested out.
	verifiedRes, err := service.QueryWithOptions(ctx, "liquidity", QueryOptions{
		Limit:        5,
		VerifiedOnly: true,
	})
	if err != nil || len(verifiedRes.Matches) != 1 || verifiedRes.Matches[0].Key != "topic.verified" {
		t.Fatalf("verified query dropped target under draft noise: %#v %v", verifiedRes.Matches, err)
	}

	// Querying "topic" with --verified must only expose topic.verified in Paths (no draft leakage).
	pathRes, err := service.QueryWithOptions(ctx, "topic", QueryOptions{
		Limit:        10,
		VerifiedOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pathRes.Paths {
		if strings.Contains(p, "draft") {
			t.Fatalf("draft path leaked into --verified Paths: %#v", pathRes.Paths)
		}
	}
	if len(pathRes.Paths) != 1 || pathRes.Paths[0] != "topic.verified" {
		t.Fatalf("unexpected verified Paths: %#v", pathRes.Paths)
	}
}

func TestSupersedesExistenceAndDraftReplacementProtection(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "supersedes-guard.db"), "demo")

	// Unit-verify dangling supersedes link is ignored by analyzeMemoryLogic.
	baseMem := memory.Memory{Key: "a.one", Kind: memory.Decision, Status: memory.StatusVerified}
	dangling := analyzeMemoryLogic(baseMem, []memory.Link{{FromKey: "ghost.key", ToKey: "a.one", Relation: memory.RelationSupersedes}}, false, func(string) (memory.Memory, bool) {
		return memory.Memory{}, false
	})
	if len(dangling.SupersededBy) != 0 || dangling.SupersededForRanking {
		t.Fatalf("dangling supersedes link was not ignored: %#v", dangling)
	}

	v1 := "Core settlement policy requires dual approval."
	v2 := "Draft settlement policy proposal with single approval."
	if _, err := service.RememberWithOptions(ctx, "policy.v1", memory.Decision, &v1, nil, RememberOptions{Verified: true, Pin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "policy.v2", memory.Decision, &v2, nil, RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "policy.v2", "policy.v1", memory.RelationSupersedes); err != nil {
		t.Fatal(err)
	}

	// Normal query: verified pinned policy.v1 is NOT demoted by draft policy.v2 (retains pinned boost, outranks draft),
	// while still showing policy.v2 in SupersededBy metadata.
	normalRes, err := service.Query(ctx, "settlement policy approval", 5)
	if err != nil || len(normalRes.Matches) < 2 {
		t.Fatalf("normal query failed: %#v %v", normalRes, err)
	}
	if normalRes.Matches[0].Key != "policy.v1" {
		t.Fatalf("draft replacement demoted verified pinned memory: got %q first", normalRes.Matches[0].Key)
	}
	if len(normalRes.Matches[0].SupersededBy) != 1 || normalRes.Matches[0].SupersededBy[0] != "policy.v2" {
		t.Fatalf("expected draft replacement metadata on normal query: %#v", normalRes.Matches[0].SupersededBy)
	}
	for _, sig := range normalRes.Matches[0].Signals {
		if sig.Kind == "superseded" {
			t.Fatalf("verified memory received superseded penalty from draft replacement: %#v", normalRes.Matches[0].Signals)
		}
	}

	// --verified query: draft replacement is excluded from SupersededBy as well.
	verifiedRes, err := service.QueryWithOptions(ctx, "settlement policy approval", QueryOptions{Limit: 5, VerifiedOnly: true})
	if err != nil || len(verifiedRes.Matches) != 1 || verifiedRes.Matches[0].Key != "policy.v1" {
		t.Fatalf("verified query failed: %#v %v", verifiedRes, err)
	}
	if len(verifiedRes.Matches[0].SupersededBy) != 0 {
		t.Fatalf("draft replacement leaked into --verified SupersededBy: %#v", verifiedRes.Matches[0].SupersededBy)
	}

	// Once policy.v2 is verified via standalone --verified, policy.v1 loses pinned boost, receives 0.15x penalty, and policy.v2 ranks first.
	if res, err := service.RememberWithOptions(ctx, "policy.v2", "", nil, nil, RememberOptions{Verified: true}); err != nil || res.Action != "updated" {
		t.Fatalf("verify policy.v2 failed: %#v %v", res, err)
	}
	afterRes, err := service.QueryWithOptions(ctx, "settlement policy approval", QueryOptions{Limit: 5, VerifiedOnly: true})
	if err != nil || len(afterRes.Matches) < 2 || afterRes.Matches[0].Key != "policy.v2" {
		t.Fatalf("verified replacement did not rank first: %#v %v", afterRes.Matches, err)
	}
	if len(afterRes.Matches[1].SupersededBy) != 1 || afterRes.Matches[1].SupersededBy[0] != "policy.v2" {
		t.Fatalf("verified supersededBy missing: %#v", afterRes.Matches[1])
	}
}

func TestPinnedDraftMemoryProtectedFromDraftSupersedes(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "pinned-draft-supersedes.db"), "demo")

	v1 := "Pinned draft reserve policy requires 180 day buffer."
	v2 := "Unverified reserve policy proposal with 30 day buffer."
	if _, err := service.RememberWithOptions(ctx, "reserve.v1", memory.Decision, &v1, nil, RememberOptions{Pin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "reserve.v2", memory.Decision, &v2, nil, RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "reserve.v2", "reserve.v1", memory.RelationSupersedes); err != nil {
		t.Fatal(err)
	}

	// Pinned + draft memory must NOT lose pinned boost or be demoted by a draft replacement.
	beforeRes, err := service.Query(ctx, "reserve policy buffer", 5)
	if err != nil || len(beforeRes.Matches) < 2 {
		t.Fatalf("query failed: %#v %v", beforeRes, err)
	}
	if beforeRes.Matches[0].Key != "reserve.v1" {
		t.Fatalf("draft replacement demoted pinned draft memory: got %q first", beforeRes.Matches[0].Key)
	}
	if len(beforeRes.Matches[0].SupersededBy) != 1 || beforeRes.Matches[0].SupersededBy[0] != "reserve.v2" {
		t.Fatalf("expected SupersededBy metadata on pinned draft memory: %#v", beforeRes.Matches[0].SupersededBy)
	}
	hasPinned := false
	for _, sig := range beforeRes.Matches[0].Signals {
		if sig.Kind == "pinned" {
			hasPinned = true
		}
		if sig.Kind == "superseded" {
			t.Fatalf("pinned draft memory received superseded penalty from draft replacement: %#v", beforeRes.Matches[0].Signals)
		}
	}
	if !hasPinned {
		t.Fatalf("pinned draft memory lost pinned signal under draft replacement: %#v", beforeRes.Matches[0].Signals)
	}

	// Once reserve.v2 is verified, reserve.v1 loses pinned boost, receives superseded penalty, and reserve.v2 ranks first.
	if res, err := service.RememberWithOptions(ctx, "reserve.v2", "", nil, nil, RememberOptions{Verified: true}); err != nil || res.Action != "updated" {
		t.Fatalf("verify reserve.v2 failed: %#v %v", res, err)
	}
	afterRes, err := service.Query(ctx, "reserve policy buffer", 5)
	if err != nil || len(afterRes.Matches) < 2 {
		t.Fatalf("query after verify failed: %#v %v", afterRes, err)
	}
	if afterRes.Matches[0].Key != "reserve.v2" || afterRes.Matches[1].Key != "reserve.v1" {
		t.Fatalf("verified replacement did not rank first over pinned draft: %#v", afterRes.Matches)
	}
	hasSuperseded := false
	for _, sig := range afterRes.Matches[1].Signals {
		if sig.Kind == "pinned" {
			t.Fatalf("pinned draft memory kept pinned boost after verified replacement: %#v", afterRes.Matches[1].Signals)
		}
		if sig.Kind == "superseded" {
			hasSuperseded = true
		}
	}
	if !hasSuperseded {
		t.Fatalf("pinned draft memory missing superseded penalty after verified replacement: %#v", afterRes.Matches[1].Signals)
	}
}

func TestQueryMatchDeduplicatesMemoryNodeAndSupportsMemoryOnlyFastPath(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "fast-query.db"), "demo")

	docsDir := t.TempDir()
	for i := 0; i < 5; i++ {
		content := fmt.Sprintf("# Doc %d\nLiquidity analysis ingested document %d.\n", i, i)
		if err := os.WriteFile(filepath.Join(docsDir, fmt.Sprintf("doc-%d.md", i)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.Ingest(ctx, docsDir); err != nil {
		t.Fatal(err)
	}

	val := "Liquidity buffer decision requires 12 months runway."
	src := "reports/liquidity-2026.md"
	draftVal := "Liquidity draft experiment for quarter two."
	if _, err := service.RememberWithOptions(ctx, "thesis.liquidity", memory.Decision, &val, &src, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "exp.liquidity", memory.Note, &draftVal, nil, RememberOptions{}); err != nil {
		t.Fatal(err)
	}

	// Default query returns both memory and ingested matches; memory match strips duplicate Node.Content & Node.MaterialURI while observed keeps them.
	allRes, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Limit: 10})
	if err != nil || len(allRes.Matches) < 3 {
		t.Fatalf("default query failed: %#v %v", allRes, err)
	}
	checkedMem := false
	checkedObserved := false
	for _, match := range allRes.Matches {
		if match.Key == "thesis.liquidity" {
			checkedMem = true
			if match.Value != val || match.Source != src {
				t.Fatalf("memory match lost Value/Source: %#v", match)
			}
			if match.Node.Content != "" || match.Node.MaterialURI != "" {
				t.Fatalf("memory match duplicated Content/MaterialURI on Node: %#v", match.Node)
			}
			if match.Node.ID == "" || match.Node.Kind != "intent" || match.Node.Ref != "thesis.liquidity" || match.Node.Owner != "durable" {
				t.Fatalf("memory match lost Node metadata: %#v", match.Node)
			}
		} else if match.Key == "" {
			if match.Node.MaterialURI == "" {
				t.Fatalf("observed match lost Node.MaterialURI: %#v", match.Node)
			}
			if match.Node.Kind == "knowledge" {
				checkedObserved = true
				if match.Node.Content == "" {
					t.Fatalf("observed knowledge match lost Node.Content: %#v", match.Node)
				}
			}
		}
	}
	if !checkedMem || !checkedObserved {
		t.Fatalf("expected both memory and observed matches: checkedMem=%v checkedObserved=%v", checkedMem, checkedObserved)
	}

	// --memory-only excludes all observed/ingested nodes and returns both verified & draft memories.
	memOnly, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Limit: 10, MemoryOnly: true})
	if err != nil || len(memOnly.Matches) != 2 {
		t.Fatalf("memory-only query mismatch: %#v %v", memOnly.Matches, err)
	}
	for _, match := range memOnly.Matches {
		if match.Key == "" || match.Node.Owner != "durable" {
			t.Fatalf("observed node leaked into memory-only query: %#v", match)
		}
	}

	// --verified also shares the memory-only fast path and excludes draft & observed nodes.
	verifiedOnly, err := service.QueryWithOptions(ctx, "Liquidity", QueryOptions{Limit: 10, VerifiedOnly: true})
	if err != nil || len(verifiedOnly.Matches) != 1 || verifiedOnly.Matches[0].Key != "thesis.liquidity" {
		t.Fatalf("verified query mismatch: %#v %v", verifiedOnly.Matches, err)
	}
}

func TestGetDepthLineageCycleSafetyAndContradictionSourceUpdatedAt(t *testing.T) {
	ctx := context.Background()
	service := openTestService(t, filepath.Join(t.TempDir(), "lineage.db"), "demo")

	valA, srcA := "Core thesis A", "docs/a.md"
	valB, srcB := "Supporting model B", "docs/b.md"
	valC, srcC := "Replacement assumption C", "docs/c.md"
	valRisk, srcRisk := "Counter-evidence risk", "docs/risk.md"

	if _, err := service.RememberWithOptions(ctx, "node.a", memory.Decision, &valA, &srcA, RememberOptions{Verified: true, Pin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "node.b", memory.Note, &valB, &srcB, RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "node.c", memory.Decision, &valC, &srcC, RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "node.risk", memory.Note, &valRisk, &srcRisk, RememberOptions{}); err != nil {
		t.Fatal(err)
	}

	if _, err := service.Link(ctx, "node.a", "node.b", "depends_on"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "node.c", "node.b", memory.RelationSupersedes); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "node.a", "node.risk", memory.RelationContradicts); err != nil {
		t.Fatal(err)
	}

	// Depth 1 preserves exact backward-compatible behavior (no Lineage) and includes contradiction source & updatedAt.
	d1, err := service.GetWithDepth(ctx, "node.a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(d1.Lineage) != 0 {
		t.Fatalf("depth 1 should not populate Lineage: %#v", d1.Lineage)
	}
	if len(d1.Contradictions) != 1 || d1.Contradictions[0].Source != srcRisk || d1.Contradictions[0].UpdatedAt == "" {
		t.Fatalf("contradiction missing source or updatedAt: %#v", d1.Contradictions)
	}

	// Depth 2 reaches node.c via node.b at depth 2.
	d2, err := service.GetWithDepth(ctx, "node.a", 2)
	if err != nil {
		t.Fatal(err)
	}
	var foundC *LineageEntry
	for index := range d2.Lineage {
		if d2.Lineage[index].Key == "node.c" {
			foundC = &d2.Lineage[index]
			break
		}
	}
	if foundC == nil || foundC.Depth != 2 || foundC.ViaRelation != memory.RelationSupersedes || foundC.FromKey != "node.b" || foundC.Source != srcC || foundC.UpdatedAt == "" {
		t.Fatalf("depth 2 lineage missing node.c details: %#v", d2.Lineage)
	}

	// Cycle A -> B -> A terminates cleanly without infinite loop or duplicate entries.
	if _, err := service.Link(ctx, "node.b", "node.a", "related_to"); err != nil {
		t.Fatal(err)
	}
	d5, err := service.GetWithDepth(ctx, "node.a", 5)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, entry := range d5.Lineage {
		if entry.Key == "node.a" || seen[entry.Key] {
			t.Fatalf("cycle produced root or duplicate lineage entry: %#v", d5.Lineage)
		}
		seen[entry.Key] = true
	}

	// Out-of-range depth is rejected.
	for _, bad := range []int{0, -1, 6} {
		if _, err := service.GetWithDepth(ctx, "node.a", bad); err == nil {
			t.Fatalf("invalid depth %d accepted", bad)
		}
	}
}
