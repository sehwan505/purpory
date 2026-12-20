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
