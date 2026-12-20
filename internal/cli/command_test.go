package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	product "github.com/sehwan505/purpory/internal/app"
	"github.com/sehwan505/purpory/internal/memory"
	"github.com/sehwan505/purpory/internal/store"
)

func openCLIService(t *testing.T, database, id string) *product.Service {
	t.Helper()
	if _, err := product.AddProject(context.Background(), database, id, "", ""); err != nil {
		t.Fatal(err)
	}
	service, err := product.Open(context.Background(), database, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	return service
}

func TestRememberGetLinkAndQueryWorkflow(t *testing.T) {
	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")

	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"remember", "decision.storage", "--kind", "decision", "--value", "Use SQLite for local memory.", "--source", "docs/adr-001.md"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "ops.backup", "--kind", "note", "--value", "Back up purpory.db daily."}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"link", "decision.storage", "ops.backup", "--relation", "supports"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "decision.storage --supports--> ops.backup") {
		t.Fatalf("unexpected link output: %q", output.String())
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"link", "--list", "decision.storage"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "decision.storage --supports--> ops.backup") {
		t.Fatalf("unexpected link list output: %q", output.String())
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"get", "decision.storage"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	gotText := output.String()
	if !strings.Contains(gotText, "Use SQLite for local memory.") || !strings.Contains(gotText, "docs/adr-001.md") || !strings.Contains(gotText, "ops.backup") {
		t.Fatalf("get output missing fields: %q", gotText)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "SQLite"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	queryText := output.String()
	if !strings.Contains(queryText, "Use SQLite for local memory.") || !strings.Contains(queryText, "docs/adr-001.md") || !strings.Contains(queryText, "ops.backup") {
		t.Fatalf("1-step query missing value/source/linked memory: %q", queryText)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "--json", "SQLite"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	var parsed product.QueryResult
	if err := json.Unmarshal(output.Bytes(), &parsed); err != nil || len(parsed.Matches) < 2 || parsed.Matches[0].Value != "Use SQLite for local memory." {
		t.Fatalf("unexpected query JSON: %#v %v", parsed, err)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"link", "--delete", "decision.storage", "ops.backup"}, bytes.NewReader(nil), &output); err != nil || strings.TrimSpace(output.String()) != "true" {
		t.Fatalf("link delete failed: %q %v", output.String(), err)
	}
}

func TestIngestOptionalDirectoryAndSingleFile(t *testing.T) {
	ctx := context.Background()
	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "brief.md"), []byte("# Strategy\nFocus on durable competitive moats.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "calc.go"), []byte("package calc\nfunc Valuation() int { return 42 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := openCLIService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")

	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"ingest", "--json", docsDir}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	var result product.IngestResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.MaterialCount != 2 || result.Processed != 2 || result.EntityCount < 3 {
		t.Fatalf("unexpected ingest result: %#v", result)
	}

	// Both ingested Markdown content and Go symbols are queryable.
	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "competitive moats"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "competitive moats") {
		t.Fatalf("ingested markdown missing from query: %q", output.String())
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "Valuation"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "Valuation()") {
		t.Fatalf("ingested Go function missing from query: %q", output.String())
	}
}

func TestMaintenanceRunsWithoutProject(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	var output, errorOutput bytes.Buffer
	if code := Run([]string{"--db", database, "maintenance"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("maintenance failed: %s", errorOutput.String())
	}
	var result product.MaintenanceResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.BytesAfter <= 0 {
		t.Fatalf("maintenance result = %#v, %v", result, err)
	}
}

func TestEmbedCLIBackfillsAllMissingNodes(t *testing.T) {
	vector := make([]float64, 512)
	vector[0] = 1
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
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
	defer server.Close()
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)

	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	for key, kind := range map[string]memory.Kind{"intent.one": memory.Decision, "knowledge.two": memory.Note} {
		value := "project context"
		if _, err := service.Remember(ctx, key, kind, &value, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.SelectModel(ctx, "embedding", "tiny-embed"); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"embed"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	var result product.EmbeddingSyncResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.Embedded != 2 {
		t.Fatalf("embed CLI did not backfill all nodes: %#v %v", result, err)
	}
}

func TestModelSelectCLIAcceptsProvider(t *testing.T) {
	service := openCLIService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	var output bytes.Buffer
	if err := runCLI(context.Background(), service, []string{"model", "select", "embedding", "openai", "text-embedding-3-small"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	var selected product.ModelSelection
	if err := json.Unmarshal(output.Bytes(), &selected); err != nil || selected.Provider != "openai" || selected.Model != "text-embedding-3-small" || selected.Dimensions != 512 {
		t.Fatalf("provider selection = %#v, %v", selected, err)
	}
}

func TestProviderConfigurationCLIUsesEncryptedDatabaseWithoutAProject(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	var output, errorOutput bytes.Buffer
	code := Run([]string{"--db", database, "model", "provider", "configure", "openai", "--url", "https://example.com/v1", "--api-key-stdin"}, strings.NewReader("secret-from-stdin\n"), &output, &errorOutput)
	if code != 0 {
		t.Fatalf("configure provider failed: %s", errorOutput.String())
	}
	var configured product.ProviderState
	if err := json.Unmarshal(output.Bytes(), &configured); err != nil || !configured.Configured || configured.CredentialSource != "database" || strings.Contains(output.String(), "secret-from-stdin") {
		t.Fatalf("configured provider = %#v, %v; output=%q", configured, err, output.String())
	}
	databaseBytes, err := os.ReadFile(database)
	if err != nil || bytes.Contains(databaseBytes, []byte("secret-from-stdin")) {
		t.Fatalf("database contains plaintext credential: %v", err)
	}

	output.Reset()
	errorOutput.Reset()
	code = Run([]string{"--db", database, "model", "provider", "status"}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 || strings.Contains(output.String(), "secret-from-stdin") || !strings.Contains(output.String(), "https://example.com/v1") {
		t.Fatalf("provider status failed: code=%d output=%q error=%q", code, output.String(), errorOutput.String())
	}

	output.Reset()
	errorOutput.Reset()
	code = Run([]string{"--db", database, "model", "provider", "clear-key", "openai"}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 {
		t.Fatalf("clear provider key failed: %s", errorOutput.String())
	}
}

func TestMemoryLifecycleCLI(t *testing.T) {
	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "purpory.db"), "demo")
	value := "first"
	if _, err := service.Remember(ctx, "knowledge.demo", memory.Note, &value, nil); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"remember", "knowledge.demo", "--pin"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	// Standalone --verified promotes a pinned draft memory without --force.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "knowledge.demo", "--verified"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("standalone --verified on pinned memory failed: %v", err)
	}
	if !strings.Contains(output.String(), `"action": "updated"`) {
		t.Fatalf("unexpected standalone --verified output: %q", output.String())
	}
	entry, err := service.Memory(ctx, "knowledge.demo")
	if err != nil || entry.Status != memory.StatusVerified || !entry.Pinned {
		t.Fatalf("memory state after standalone --verified: %#v %v", entry, err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--delete", "knowledge.demo", "--force"}, bytes.NewReader(nil), &output); err != nil || output.String() != "true\n" {
		t.Fatalf("forced delete CLI failed: %q %v", output.String(), err)
	}
}

func TestModelCommandsWorkWithoutProjectOrDefault(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	var output, errorOutput bytes.Buffer

	// Zero registered projects: model status & model select succeed.
	if code := Run([]string{"--db", database, "model", "status"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("model status with 0 projects failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "model", "select", "embedding", "openai", "text-embedding-3-small"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("model select with 0 projects failed: %s", errorOutput.String())
	}

	// Two registered projects without a default: model commands still succeed.
	for _, id := range []string{"alpha", "beta"} {
		output.Reset()
		errorOutput.Reset()
		if code := Run([]string{"--db", database, "project", "add", id}, strings.NewReader(""), &output, &errorOutput); code != 0 {
			t.Fatalf("project add %s failed: %s", id, errorOutput.String())
		}
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "model", "status"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("model status with 2 projects (no default) failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "model", "select", "embedding", "ollama", "nomic-embed-text"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("model select with 2 projects (no default) failed: %s", errorOutput.String())
	}
}

func TestCLIRejectsMutuallyExclusiveFlagsAndKeepsStdoutClean(t *testing.T) {
	database := filepath.Join(t.TempDir(), "purpory.db")
	service := openCLIService(t, database, "demo")
	ctx := context.Background()

	// Invalid flag must not write usage text to stdout.
	var output, errorOutput bytes.Buffer
	if code := Run([]string{"--db", database, "query", "--unknown-flag", "test"}, strings.NewReader(""), &output, &errorOutput); code == 0 {
		t.Fatal("unknown flag was accepted")
	}
	if output.Len() != 0 || errorOutput.Len() == 0 {
		t.Fatalf("flag error polluted stdout: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}

	// Mutually exclusive flag combinations must be rejected.
	for _, args := range [][]string{
		{"remember", "--list", "--delete"},
		{"remember", "--list", "--verified"},
		{"remember", "--history", "a.b", "--delete"},
		{"remember", "--history", "a.b", "--verified"},
		{"link", "--list", "--relation", "supports"},
		{"link", "--list", "--delete", "a.b", "c.d"},
		{"remember", "a.b", "--pin", "--unpin"},
		{"remember", "--brief"},
		{"remember", "a.b", "--pin", "--kind", "decision"},
		{"remember", "a.b", "--delete", "--verified"},
	} {
		output.Reset()
		if err := runCLI(ctx, service, args, strings.NewReader("[]"), &output); err == nil {
			t.Fatalf("mutually exclusive flags accepted: %v", args)
		}
		if output.Len() != 0 {
			t.Fatalf("failed command polluted stdout for %v: %q", args, output.String())
		}
	}
}

func TestTrustPinBriefAndQueryFilterCLI(t *testing.T) {
	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "cli-trust.db"), "demo")

	var output bytes.Buffer
	// Save default draft memory.
	if err := runCLI(ctx, service, []string{"remember", "thesis.core", "--kind", "decision", "--value", "Maintain strong free cash flow."}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"get", "thesis.core"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "[draft]") {
		t.Fatalf("new memory missing [draft] tag in get output: %q", output.String())
	}

	// Standalone --pin followed by standalone --verified succeeds without --force.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "thesis.core", "--pin"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "thesis.core", "--verified"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"get", "thesis.core"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "[pinned]") || !strings.Contains(output.String(), "[verified]") {
		t.Fatalf("pinned/verified tags missing in get output: %q", output.String())
	}

	// Overwrite, unpin, and delete without --force must fail with clear guidance.
	for _, args := range [][]string{
		{"remember", "thesis.core", "--kind", "decision", "--value", "Changed"},
		{"remember", "thesis.core", "--unpin"},
		{"remember", "--delete", "thesis.core"},
	} {
		output.Reset()
		err := runCLI(ctx, service, args, bytes.NewReader(nil), &output)
		if err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("expected --force error for %v, got %v", args, err)
		}
	}

	// Explicit empty --value "" or --source "" with --pin must return validation error.
	for _, args := range [][]string{
		{"remember", "thesis.core", "--value", "", "--pin"},
		{"remember", "thesis.core", "--source", "   ", "--pin"},
	} {
		output.Reset()
		if err := runCLI(ctx, service, args, bytes.NewReader(nil), &output); err == nil {
			t.Fatalf("explicit empty value/source accepted for %v", args)
		}
	}

	// Forced overwrite without --verified resets status to draft while preserving pin.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "thesis.core", "--kind", "decision", "--value", "Draft revision of cash flow rule.", "--force"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("forced overwrite failed: %v", err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"get", "thesis.core"}, bytes.NewReader(nil), &output); err != nil || !strings.Contains(output.String(), "[draft]") || !strings.Contains(output.String(), "[pinned]") {
		t.Fatalf("forced unverified overwrite did not transition to draft+pinned: %q %v", output.String(), err)
	}

	// Overwrite WITH --force and --verified succeeds.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "thesis.core", "--kind", "decision", "--value", "Updated verified cash flow rule.", "--verified", "--force"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}

	// Add a contradicting draft note and check query + brief output.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "thesis.risk", "--kind", "note", "--value", "Short-term capex can reduce cash flow."}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "similarKeys") || !strings.Contains(output.String(), "thesis.core") {
		t.Fatalf("similarKeys hint missing from remember response: %q", output.String())
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"link", "thesis.core", "thesis.risk", "--relation", "contradicts"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--list", "--brief"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	briefOut := output.String()
	if !strings.Contains(briefOut, "thesis.core [decision] [pinned] [verified]") || !strings.Contains(briefOut, "thesis.risk [note] [draft]") {
		t.Fatalf("brief text output unexpected: %q", briefOut)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--list", "--brief", "--json"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	var briefJSON []product.BriefMemory
	if err := json.Unmarshal(output.Bytes(), &briefJSON); err != nil || len(briefJSON) != 2 || briefJSON[0].Key != "thesis.core" {
		t.Fatalf("brief JSON output unexpected: %#v %v", briefJSON, err)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "--verified", "cash flow"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	queryOut := output.String()
	if !strings.Contains(queryOut, "[pinned]") || !strings.Contains(queryOut, "[verified]") || !strings.Contains(queryOut, "contradicts: thesis.risk") {
		t.Fatalf("query text output missing trust/contradiction details: %q", queryOut)
	}
	if strings.Contains(queryOut, "1. thesis.risk") || strings.Contains(queryOut, "2. thesis.risk") {
		t.Fatalf("draft memory appeared as top-level match in query --verified: %q", queryOut)
	}
}

func TestRememberCLIReturnsPersistedJSONWhenEmbeddingFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		http.Error(response, "embed backend down", http.StatusInternalServerError)
	}))
	defer server.Close()
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)

	database := filepath.Join(t.TempDir(), "remember-cli-partial.db")
	var output, errorOutput bytes.Buffer
	if code := Run([]string{"--db", database, "project", "add", "demo"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project add failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "model", "select", "embedding", "ollama", "broken-embed"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("model select failed: %s", errorOutput.String())
	}

	output.Reset()
	errorOutput.Reset()
	code := Run([]string{"--db", database, "--project", "demo", "remember", "ops.partial", "--value", "Saved even if embedding fails."}, strings.NewReader(""), &output, &errorOutput)
	if code != 0 {
		t.Fatalf("remember CLI returned non-zero code %d: stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
	var saved store.SaveResult
	if err := json.Unmarshal(output.Bytes(), &saved); err != nil {
		t.Fatalf("remember CLI did not output valid SaveResult JSON (%v): stdout=%q", err, output.String())
	}
	if !saved.Persisted || saved.Action != "created" || saved.VersionID == 0 || saved.EmbeddingStatus != "failed" || len(saved.Warnings) == 0 {
		t.Fatalf("unexpected SaveResult JSON on embedding failure: %#v", saved)
	}

	// Confirm the memory is actually stored in SQLite.
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "--project", "demo", "get", "ops.partial"}, strings.NewReader(""), &output, &errorOutput); code != 0 || !strings.Contains(output.String(), "Saved even if embedding fails.") {
		t.Fatalf("persisted memory missing after partial failure: code=%d stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
}

func TestQueryCLIRendersDegradedWarningInTextAndJSON(t *testing.T) {
	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "query-degraded.db"), "demo")
	val := "Query degradation must surface warning lines."
	if _, err := service.Remember(ctx, "ops.warning", memory.Note, &val, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SelectModel(ctx, "embedding", "missing-vectors-embed"); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"query", "degradation"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "warning:") || !strings.Contains(output.String(), "ops.warning") {
		t.Fatalf("degraded query text output missing warning or match: %q", output.String())
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "--json", "degradation"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatal(err)
	}
	var parsed product.QueryResult
	if err := json.Unmarshal(output.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal query JSON: %v", err)
	}
	if parsed.Meta == nil || !parsed.Meta.VectorRequested || parsed.Meta.VectorUsed || !parsed.Meta.Degraded || len(parsed.Meta.Warnings) == 0 {
		t.Fatalf("query JSON meta missing degraded telemetry: %#v", parsed.Meta)
	}
}

func TestRememberValueStdinBatchListFiltersKindPreservationAndDeleteHistoryCLI(t *testing.T) {
	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "wave3-cli.db"), "demo")

	// 1. --value-stdin handles multiline markdown/JSON/quotes cleanly.
	multiline := "# Experiment\n{\"alpha\": \"quoted 'value'\"}\nLine 3"
	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"remember", "exp.stdin", "--kind", "decision", "--value-stdin"}, strings.NewReader(multiline), &output); err != nil {
		t.Fatalf("--value-stdin failed: %v", err)
	}
	got, err := service.Memory(ctx, "exp.stdin")
	if err != nil || got.Kind != memory.Decision || got.Value == nil || *got.Value != multiline {
		t.Fatalf("--value-stdin content mismatch: %#v %v", got, err)
	}

	// Mutual exclusion: --value and --value-stdin rejected; whitespace-only stdin rejected.
	for _, tc := range []struct {
		args  []string
		stdin string
	}{
		{[]string{"remember", "exp.stdin", "--value", "a", "--value-stdin"}, "b"},
		{[]string{"remember", "exp.empty", "--value-stdin"}, "   \n\t  "},
		{[]string{"remember", "exp.stdin", "--status", "verified"}, ""},
		{[]string{"remember", "exp.stdin", "--pinned"}, ""},
		{[]string{"remember", "exp.stdin", "--limit", "5"}, ""},
		{[]string{"remember", "--list", "--limit", "0"}, ""},
		{[]string{"remember", "--list", "--status", "bogus"}, ""},
		{[]string{"remember", "--batch", "-", "extra.key"}, `{"key":"a.b","value":"x"}`},
	} {
		output.Reset()
		if err := runCLI(ctx, service, tc.args, strings.NewReader(tc.stdin), &output); err == nil {
			t.Fatalf("invalid flag combo accepted: %v", tc.args)
		}
	}

	// 2. Updating existing decision without --kind preserves decision kind.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "exp.stdin", "--value", "Updated without kind"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("update without --kind failed: %v", err)
	}
	got, err = service.Memory(ctx, "exp.stdin")
	if err != nil || got.Kind != memory.Decision || *got.Value != "Updated without kind" {
		t.Fatalf("decision kind demoted on update without --kind: %#v %v", got, err)
	}

	// 3. Delete clears history (`[]`) and key reuse records only 1 version.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--delete", "exp.stdin"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--history", "exp.stdin"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("history after delete failed: %v", err)
	}
	if strings.TrimSpace(output.String()) != "[]" {
		t.Fatalf("expected [] for deleted key history, got %q", output.String())
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "exp.stdin", "--kind", "decision", "--value", "Fresh reuse"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("reuse key failed: %v", err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--history", "exp.stdin"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("history after reuse failed: %v", err)
	}
	var versions []memory.Version
	if err := json.Unmarshal(output.Bytes(), &versions); err != nil || len(versions) != 1 || *versions[0].Value != "Fresh reuse" {
		t.Fatalf("reused key history unexpected: %#v %v", versions, err)
	}

	// 4. --batch from stdin and from file path, including pin protection and --force.
	ndjson := strings.Join([]string{
		`{"key":"batch.core","kind":"decision","value":"Core invariant","source":"docs/core.md","verified":true,"pin":true}`,
		`{"op":"remember","key":"batch.note","kind":"note","value":"Draft note"}`,
		`{"op":"remember","key":"batch.ref","kind":"reference","source":"https://example.com/spec","verified":true}`,
		`{"op":"link","fromKey":"batch.core","toKey":"batch.note","relation":"depends_on"}`,
	}, "\n") + "\n"
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--batch", "-"}, strings.NewReader(ndjson), &output); err != nil {
		t.Fatalf("remember --batch - failed: %v", err)
	}
	var batchRes store.BatchResult
	if err := json.Unmarshal(output.Bytes(), &batchRes); err != nil || !batchRes.Persisted || batchRes.Applied != 4 || batchRes.Memories != 3 || batchRes.Links != 1 {
		t.Fatalf("unexpected batch result: %#v %v", batchRes, err)
	}

	// File-based batch trying to mutate pinned key without --force fails atomically.
	batchFile := filepath.Join(t.TempDir(), "ops.jsonl")
	if err := os.WriteFile(batchFile, []byte("{\"key\":\"batch.temp\",\"value\":\"should rollback\"}\n{\"key\":\"batch.core\",\"value\":\"unauthorized\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--batch", batchFile}, bytes.NewReader(nil), &output); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected --force error for pinned batch update, got %v", err)
	}
	if _, err := service.Memory(ctx, "batch.temp"); err == nil {
		t.Fatal("failed file batch did not roll back earlier item")
	}

	// With --force, file batch succeeds and preserves decision kind on batch.core.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--batch", batchFile, "--force"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("forced file batch failed: %v", err)
	}
	if core, err := service.Memory(ctx, "batch.core"); err != nil || core.Kind != memory.Decision || *core.Value != "unauthorized" {
		t.Fatalf("forced batch did not update/preserve kind: %#v %v", core, err)
	}

	// 5. --list filters (--status, --kind, --pinned, --limit) in both normal and --brief modes.
	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--list", "--status", "verified", "--kind", "reference"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("filtered --list failed: %v", err)
	}
	var filteredMems []memory.Memory
	if err := json.Unmarshal(output.Bytes(), &filteredMems); err != nil || len(filteredMems) != 1 || filteredMems[0].Key != "batch.ref" {
		t.Fatalf("filtered --list mismatch: %#v %v", filteredMems, err)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"remember", "--list", "--brief", "--json", "--pinned", "--limit", "1"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("filtered --list --brief --json failed: %v", err)
	}
	var briefPinned []product.BriefMemory
	if err := json.Unmarshal(output.Bytes(), &briefPinned); err != nil || len(briefPinned) != 1 || briefPinned[0].Key != "batch.core" {
		t.Fatalf("filtered --list --brief mismatch: %#v %v", briefPinned, err)
	}
}

func TestGetDepthAndQueryFastFlagsCLI(t *testing.T) {
	ctx := context.Background()
	service := openCLIService(t, filepath.Join(t.TempDir(), "wave3-query-get.db"), "demo")

	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "guide.md"), []byte("# Margin\nMargin ingested note.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ingest(ctx, docsDir); err != nil {
		t.Fatal(err)
	}

	vA, sA := "Margin target 70 percent", "reports/q1.md"
	vB, sB := "Blackwell ramp assumption", "reports/q2.md"
	vC, sC := "Supply chain lead time", "reports/q3.md"
	vRisk, sRisk := "Pricing pressure risk", "reports/risk.md"
	if _, err := service.RememberWithOptions(ctx, "chain.a", memory.Decision, &vA, &sA, product.RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "chain.b", memory.Note, &vB, &sB, product.RememberOptions{Verified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "chain.c", memory.Note, &vC, &sC, product.RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RememberWithOptions(ctx, "chain.risk", memory.Note, &vRisk, &sRisk, product.RememberOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "chain.a", "chain.b", "depends_on"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "chain.b", "chain.c", "depends_on"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(ctx, "chain.a", "chain.risk", memory.RelationContradicts); err != nil {
		t.Fatal(err)
	}

	// get --depth 2 text & JSON include lineage depth 2 and contradiction source/updatedAt.
	var output bytes.Buffer
	if err := runCLI(ctx, service, []string{"get", "chain.a", "--depth", "2"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("get --depth 2 text failed: %v", err)
	}
	text := output.String()
	if !strings.Contains(text, "lineage:") || !strings.Contains(text, "[depth 2] chain.c") || !strings.Contains(text, "[source: reports/risk.md]") {
		t.Fatalf("get --depth 2 text missing lineage or contradiction source: %q", text)
	}

	output.Reset()
	if err := runCLI(ctx, service, []string{"get", "chain.a", "--depth", "2", "--json"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("get --depth 2 --json failed: %v", err)
	}
	var getRes product.GetResult
	if err := json.Unmarshal(output.Bytes(), &getRes); err != nil || len(getRes.Lineage) != 3 || len(getRes.Contradictions) != 1 || getRes.Contradictions[0].Source != sRisk || getRes.Contradictions[0].UpdatedAt == "" {
		t.Fatalf("get --depth 2 --json mismatch: %#v %v", getRes, err)
	}

	// query --memory-only --no-embed --json skips ingested doc and strips duplicated node.content/node.materialUri.
	output.Reset()
	if err := runCLI(ctx, service, []string{"query", "--memory-only", "--no-embed", "--json", "Margin"}, bytes.NewReader(nil), &output); err != nil {
		t.Fatalf("query --memory-only --no-embed failed: %v", err)
	}
	var rawQuery map[string]any
	if err := json.Unmarshal(output.Bytes(), &rawQuery); err != nil {
		t.Fatal(err)
	}
	var parsed product.QueryResult
	if err := json.Unmarshal(output.Bytes(), &parsed); err != nil || len(parsed.Matches) == 0 || parsed.Matches[0].Key != "chain.a" {
		t.Fatalf("query --memory-only result unexpected: %#v %v", parsed, err)
	}
	for _, match := range parsed.Matches {
		if match.Key == "" {
			t.Fatalf("ingested doc leaked into query --memory-only: %#v", match)
		}
		if match.Node.Content != "" || match.Node.MaterialURI != "" {
			t.Fatalf("memory match duplicated Node.Content/MaterialURI: %#v", match.Node)
		}
	}
	if parsed.Meta == nil || parsed.Meta.VectorRequested || parsed.Meta.VectorUsed || parsed.Meta.Degraded {
		t.Fatalf("unexpected meta for --no-embed: %#v", parsed.Meta)
	}
}

func TestGlobalAndSubcommandJSONConsistencyAndEmptyArrays(t *testing.T) {
	database := filepath.Join(t.TempDir(), "json-consistency.db")
	docsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(docsDir, "note.md"), []byte("# Title\nBody text.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runJSON := func(args ...string) []byte {
		t.Helper()
		var out, errOut bytes.Buffer
		code := Run(args, strings.NewReader(""), &out, &errOut)
		if code != 0 {
			t.Fatalf("command %v failed (code=%d): stderr=%q stdout=%q", args, code, errOut.String(), out.String())
		}
		if !json.Valid(out.Bytes()) {
			t.Fatalf("command %v did not emit valid JSON: %q", args, out.String())
		}
		return out.Bytes()
	}

	// Empty project list must return [] not null.
	emptyProjBytes := runJSON("--db", database, "project", "list", "--json")
	if strings.Contains(string(emptyProjBytes), `"projects": null`) || !strings.Contains(string(emptyProjBytes), `"projects": []`) {
		t.Fatalf("empty project list did not serialize []: %s", emptyProjBytes)
	}

	// version default is plain text; version --json and --json version output {"version":"..."}.
	var vOut, vErr bytes.Buffer
	if code := Run([]string{"--db", database, "version"}, strings.NewReader(""), &vOut, &vErr); code != 0 || strings.TrimSpace(vOut.String()) != product.Version {
		t.Fatalf("plain version changed: code=%d out=%q err=%q", code, vOut.String(), vErr.String())
	}
	for _, args := range [][]string{
		{"--db", database, "version", "--json"},
		{"--db", database, "--json", "version"},
	} {
		var ver struct {
			Version string `json:"version"`
		}
		raw := runJSON(args...)
		if err := json.Unmarshal(raw, &ver); err != nil || ver.Version != product.Version {
			t.Fatalf("version JSON mismatch for %v: %s", args, raw)
		}
	}

	// All commands accept both global --json and subcommand --json.
	runJSON("--db", database, "--json", "project", "add", "demo", "--name", "Demo")
	runJSON("--db", database, "project", "--json", "list")
	runJSON("--db", database, "project", "use", "demo", "--json")

	// Empty remember --list and --history must return [] not null.
	if got := strings.TrimSpace(string(runJSON("--db", database, "--project", "demo", "remember", "--list", "--json"))); got != "[]" {
		t.Fatalf("empty remember --list = %q, want []", got)
	}
	if got := strings.TrimSpace(string(runJSON("--db", database, "--project", "demo", "remember", "--history", "missing.key", "--json"))); got != "[]" {
		t.Fatalf("empty remember --history = %q, want []", got)
	}

	runJSON("--db", database, "--project", "demo", "remember", "alpha.one", "--value", "Alpha value", "--json")
	runJSON("--db", database, "--project", "demo", "--json", "remember", "alpha.two", "--value", "Beta value")
	runJSON("--db", database, "--project", "demo", "--json", "remember", "--list", "--brief")
	runJSON("--db", database, "--project", "demo", "--json", "get", "alpha.one")
	runJSON("--db", database, "--project", "demo", "get", "alpha.one", "--json")
	runJSON("--db", database, "--project", "demo", "--json", "link", "alpha.one", "alpha.two", "--relation", "supports")
	runJSON("--db", database, "--project", "demo", "--json", "link", "--list", "alpha.one")
	runJSON("--db", database, "--project", "demo", "link", "--delete", "alpha.one", "alpha.two", "--json")
	runJSON("--db", database, "--project", "demo", "--json", "query", "Alpha")
	runJSON("--db", database, "--project", "demo", "--json", "ingest", docsDir)
	runJSON("--db", database, "--project", "demo", "embed", "status", "--json")
	runJSON("--db", database, "--project", "demo", "--json", "embed", "status")
	runJSON("--db", database, "model", "status", "--json")
	runJSON("--db", database, "--json", "model", "status")
	runJSON("--db", database, "model", "--json", "provider", "status")
	runJSON("--db", database, "model", "provider", "status", "--json")
	runJSON("--db", database, "model", "select", "embedding", "openai", "text-embedding-3-small", "--json")
	runJSON("--db", database, "maintenance", "--json")
	runJSON("--db", database, "--json", "maintenance")
	runJSON("--db", database, "project", "remove", "demo", "--json")
}

func TestRememberBatchCLIReturnsPersistedJSONWhenEmbeddingFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		http.Error(response, "embed backend down", http.StatusInternalServerError)
	}))
	defer server.Close()
	t.Setenv("PURPORY_OLLAMA_URL", server.URL)

	database := filepath.Join(t.TempDir(), "batch-cli-partial.db")
	var output, errorOutput bytes.Buffer
	if code := Run([]string{"--db", database, "project", "add", "demo"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("project add failed: %s", errorOutput.String())
	}
	output.Reset()
	errorOutput.Reset()
	if code := Run([]string{"--db", database, "model", "select", "embedding", "ollama", "broken-embed"}, strings.NewReader(""), &output, &errorOutput); code != 0 {
		t.Fatalf("model select failed: %s", errorOutput.String())
	}

	ndjson := "{\"key\":\"batch.p1\",\"kind\":\"decision\",\"value\":\"Batch persisted item 1\"}\n{\"key\":\"batch.p2\",\"value\":\"Batch persisted item 2\"}\n{\"op\":\"link\",\"fromKey\":\"batch.p1\",\"toKey\":\"batch.p2\",\"relation\":\"depends_on\"}\n"
	output.Reset()
	errorOutput.Reset()
	code := Run([]string{"--db", database, "--project", "demo", "remember", "--batch", "-", "--json"}, strings.NewReader(ndjson), &output, &errorOutput)
	if code != 0 {
		t.Fatalf("remember --batch CLI returned non-zero %d: stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
	var saved store.BatchResult
	if err := json.Unmarshal(output.Bytes(), &saved); err != nil {
		t.Fatalf("invalid BatchResult JSON (%v): %q", err, output.String())
	}
	if !saved.Persisted || saved.Applied != 3 || saved.EmbeddingStatus != "failed" || len(saved.Warnings) == 0 {
		t.Fatalf("unexpected BatchResult on partial failure: %#v", saved)
	}
}
