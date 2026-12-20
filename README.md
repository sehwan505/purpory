# Purpory

Purpory is a lightweight, local project-memory CLI written in Go and backed by
SQLite. It focuses on durable **memory storage and recall** (`remember`, `get`,
`link`, `query`) with optional local/external semantic embeddings and optional
document/code ingestion (`ingest <path>`).

Projects do **not** require a local folder, Git repository, or codebase. Purpory
works equally well for domain research, operations, and knowledge management
(such as investment research and report workflows) as well as software
development.

## Install

Install on macOS or Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/sehwan505/purpory/main/install.sh | sh
```

Install on Windows (PowerShell):

```powershell
$installer = "$env:TEMP\purpory-install.ps1"
Invoke-WebRequest https://raw.githubusercontent.com/sehwan505/purpory/main/install.ps1 -OutFile $installer
powershell -ExecutionPolicy Bypass -File $installer
```

To build and install from source (Go 1.25+):

```sh
make install
# or build directly:
go build -o build/purpory ./cmd/purpory
```

Remove with `make uninstall` or `./install.ps1 -Uninstall` (keeps data in
`~/.purpory`).

## Quick Start

### 1. Create and select a project (no folder or Git required)

```sh
purpory project add research --name "Market Research" --desc "Company memos and investment theses"
purpory project use research
purpory project list
```

Project selection priority: `--project <ID>` > `PURPORY_PROJECT_ID` >
nearest regular `.purpory` marker file > default project
(`purpory project use <ID>`). When only one project exists, it is selected
automatically. See [docs/MEMORY_GUIDE.md](docs/MEMORY_GUIDE.md) for session
protocols, trust/logic workflows, and multi-agent project selection.

### 2. Store, link, inspect, and recall memories

```sh
# Store a decision or note with optional value + source reference (defaults to draft)
purpory remember thesis.moat --kind decision \
  --value "Prioritize businesses with recurring cash flow and pricing power." \
  --source "reports/2026-framework.md"

# Read multiline/quoted values cleanly from stdin, or apply atomic NDJSON batches (memories + links)
cat <<'EOF' | purpory remember thesis.notes --kind note --value-stdin
Multiline markdown or "quoted" experiment notes without shell escaping.
EOF
purpory remember --batch - <<'EOF'
{"key":"exp.a","kind":"decision","value":"Use WAL mode","verified":true}
{"key":"exp.b","value":"Keep batch writes atomic"}
{"op":"link","fromKey":"exp.a","toKey":"exp.b","relation":"depends_on"}
EOF

# Promote to verified and pin core invariants (protected against overwrite/unpin/delete without --force)
purpory remember thesis.moat --verified
purpory remember thesis.moat --pin

purpory remember checklist.earnings --kind note --verified \
  --value "Verify gross margin trend and FCF conversion every quarter."

# Connect related memories (any label; native semantics for contradicts and supersedes)
purpory link checklist.earnings thesis.moat --relation supports
purpory link --list thesis.moat

# Read a single memory, its links, trust/logic signals, and optional multi-hop lineage (--depth 1-5)
purpory get thesis.moat
purpory get thesis.moat --depth 2 --json

# 1-step recall (--verified, --memory-only, --no-embed for fast offline/lexical lookup)
purpory query "cash flow margin"
purpory query --verified "cash flow"
purpory query --memory-only --no-embed --json "cash flow margin"

# Compact session-start index with filters, history, and deletion
purpory remember --list --brief
purpory remember --list --brief --status verified --kind decision --pinned --limit 10
purpory remember --list
purpory remember --history thesis.moat
purpory remember --delete checklist.earnings

# Consistent JSON output across all commands (global or subcommand --json)
purpory --json version
purpory version --json
```

### 3. Optional ingestion of documents or source code (`ingest <path>`)

When you also want to search local documents (Markdown, plain text, YAML, JSON)
or source code (Go, Python, JS/TS, Java, Kotlin, Rust) alongside your memories,
explicitly ingest a file or directory:

```sh
purpory ingest ./reports
purpory ingest ./src/service.go
purpory query "valuation model"
```

`ingest` walks only the given `<path>` without inspecting parent `.git`
directories, and preserves all durable memories and memory links.

### 4. Optional semantic embeddings (`embed` & `model`)

Purpory works offline out of the box with SQLite FTS5 and linked-memory
ranking. To enable semantic recall via Ollama or an OpenAI-compatible API:

```sh
# Local Ollama
purpory model status
purpory model start
purpory model install qwen3-embedding:0.6b embedding
purpory embed

# OpenAI-compatible API (secret via stdin only)
printf '%s\n' "$OPENAI_API_KEY" | purpory model provider configure openai \
  --url https://api.openai.com/v1 --api-key-stdin
purpory model select embedding openai text-embedding-3-small
purpory embed
```

### 5. Maintenance

```sh
purpory maintenance   # prune old versions & orphan embeddings, VACUUM SQLite
```

## Configuration & Storage

- Database path: `~/.purpory/purpory.db` (override with `--db PATH` or `PURPORY_DATABASE`)
- Encrypted provider credentials: stored in SQLite using a sibling `purpory.db.key` (`0600`)
- Environment overrides: `PURPORY_PROJECT_ID`, `PURPORY_OLLAMA_URL`, `PURPORY_OPENAI_API_KEY`, `PURPORY_OPENAI_BASE_URL`, `PURPORY_EMBEDDING_PROVIDER`, `PURPORY_EMBEDDING_MODEL`, `PURPORY_EMBEDDING_DIMENSIONS`

## Development

Read [memory guide](docs/MEMORY_GUIDE.md), [architecture](docs/ARCHITECTURE.md), and [code conventions](docs/CONVENTIONS.md).

```sh
go fmt ./...
go vet ./...
go test ./...
make product-eval
```
