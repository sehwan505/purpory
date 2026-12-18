# Purpory

Purpory is a standalone local project-context CLI written in Go. It discovers a
project's Materials, preserves authored knowledge, and prepares the right
context for the current task. Source code is one Material, not a product
boundary. The preserved Python implementation lives at `../purpory-python` as
the migration reference.

The rewrite follows three rules, in this order:

1. Simplicity: use the standard library and direct code before abstractions.
2. Consistency: one vocabulary and one path for each operation.
3. Extensibility: add small consumer-owned interfaces only at real boundaries.

Read [the architecture](docs/ARCHITECTURE.md), [code conventions](docs/CONVENTIONS.md),
and [migration scope](docs/MIGRATION.md) before adding code.

## Install

Install the CLI on macOS or Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/sehwan505/purpory/main/install.sh | sh
```

On Windows, download and run the PowerShell installer:

```powershell
$installer = "$env:TEMP\purpory-install.ps1"
Invoke-WebRequest https://raw.githubusercontent.com/sehwan505/purpory/main/install.ps1 -OutFile $installer
powershell -ExecutionPolicy Bypass -File $installer
```

Downloaded release assets are verified against the release SHA-256 checksums.
The CLI goes in the user-local binary directory, so installation does not
require administrator access.

To build and install from this source checkout:

```sh
make install
```

Windows source builds use `./install.ps1 -Local`. Remove a local installation
with `make uninstall` or `./install.ps1 -Uninstall`. Uninstalling executables
deliberately keeps project data in `~/.purpory`.

You can also download `purpory-cli-*` from the latest GitHub release and place
the `purpory` executable on your `PATH`.

Set up and index the current project in one command:

```sh
purpory setup .
```

No model is required for the first run.

Source builds require Go 1.25+:

```sh
go build -o build/purpory ./cmd/purpory
```

The standalone CLI provides automation-friendly commands:

```sh
purpory project add .
purpory --root /path/to/worktree project resolve
purpory project list
purpory project remove PROJECT_ID
purpory update
purpory update --json
purpory remember --kind decision --value "Use SQLite" decision.database
purpory --root /path/to/worktree --expect-project PROJECT_ID remember --list
purpory remember --confirm decision.database
purpory remember --batch changes.json          # preview
purpory remember --batch changes.json --apply  # optimistic, atomic apply
purpory query "database decision"                       # up to five navigation hints
purpory explain game.lol.play-rule game.lol.items       # load selected evidence
purpory path "game.lol.play-rule" "file:docs/rules.md" # inspect relationships
purpory query --json "database decision"                # machine-readable navigation result
purpory prepare "How does project update work?"
purpory prepare --session agent-1 --budget 2000 --json "How does project update work?"
purpory review list open
purpory model status
purpory model start
purpory model install qwen3-embedding:0.6b embedding
purpory model select embedding openai text-embedding-3-small
purpory embed                              # fill every missing intent/knowledge embedding
purpory embed 100                          # optionally bound one backfill run
purpory maintenance                        # prune bounded history/orphan vectors and VACUUM SQLite
```

Register a Project once with `project add` before using project-scoped commands.
Ordinary CLI commands resolve the working directory against registered Projects
and never create one implicitly.
`project resolve` performs that lookup through a read-only database connection.
`--expect-project` verifies automatic resolution before `remember`,
`query`, or `explain`; it cannot be combined with `--project` or
`PURPORY_PROJECT_ID` and does not refresh workspace assignments.
`project remove` only unregisters a Project; its stored history is preserved and
becomes available again if the same ID is registered later.

Memories and durable links change through explicit writes. Git repositories are
observed as one Resource with all local worktrees represented as Views; indexing
honors Git's standard ignore rules. Non-Git folders use the same workspace model.

`purpory update` discovers all local Materials, fingerprints them, extracts only
new or changed inputs, resolves project-wide relationships, and publishes the
new knowledge snapshot atomically.

Run `purpory maintenance` periodically after updates. It preserves each memory's
original version plus its 99 newest revisions and any revision referenced by a
review, retains the newest 100 navigation events per Session, removes orphan
embeddings, and compacts SQLite.

Data is stored in `~/.purpory/purpory.db`. Set `PURPORY_DATABASE` to use another
database and `PURPORY_OLLAMA_URL` to use a non-default Ollama endpoint.
`prepare` directly retrieves context using exact matches, optional embeddings,
Typed PPR ranking, session navigation, and token budgeting. Empty retrieval and
greetings return `skip`; there is no model classification or generated question.
With a fixed project snapshot, session state, and embedding response, retrieval
is deterministic.

Configure an OpenAI-compatible API from the CLI without putting its secret in
shell history:

```sh
printf '%s\n' "$OPENAI_API_KEY" | purpory model provider configure openai \
  --url https://api.openai.com/v1 --api-key-stdin
purpory model provider status
purpory model provider clear-key openai
```

The endpoint and encrypted API key are stored in Purpory's global database; the
local encryption key is written beside the database as `purpory.db.key` with
mode `0600` where supported. Back up both files for recovery, but treat the key
file as a secret. Secrets never appear in command output. Environment
variables `PURPORY_OPENAI_API_KEY` and `PURPORY_OPENAI_BASE_URL` override saved
values; remote endpoints must use HTTPS. Selecting an external embedding provider sends knowledge and query text to that
service. The only model role is `embedding`; choose Ollama or an OpenAI-compatible
provider. Dimensions default to 512 and can be set through
`PURPORY_EMBEDDING_DIMENSIONS`. Provider and model can be overridden with
`PURPORY_EMBEDDING_PROVIDER` and `PURPORY_EMBEDDING_MODEL`.

Vectors are isolated by provider, model, and dimensions. Changing the binding
makes nodes pending until an explicit `purpory embed`. Explicit memory writes
refresh vectors for the selected binding. Embedding timeout/fallback behavior
is unchanged.

Existing databases migrate automatically. Before removing model-decision tables
and credentials, migration 27 saves a database-only backup at
`purpory.db.before-027-*.bak` beside the database; retain the sibling encryption
key to recover encrypted credentials. Durable memories, versions, graph links,
sessions, reviews, navigation, and embeddings are preserved. Historical migration
files remain solely to upgrade existing databases; removed commands have no aliases.

Run the model-free first-value and retrieval-budget checks with:

```sh
make product-eval
```
