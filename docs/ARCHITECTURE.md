# Architecture

Purpory ships a standalone Go CLI backed by SQLite. Core storage and recall
focus on durable memories and simple links for any domain (research, operations,
writing, or software development) without requiring local directories or Git.
File/code ingestion (`ingest`) and semantic embeddings (`embed`, `model`) are
optional layers.

```text
CLI → application services → memories / links / FTS5 / Typed PPR → SQLite
                           ├ optional ingest (docs + source code)
                           └ optional embeddings → Ollama / OpenAI-compatible
```

## Packages

- `cmd/purpory`: standalone CLI entry point.
- `internal/cli`: commands, flag parsing, and output rendering.
- `internal/launch`: process-wide `--db` and `--project` argument parsing.
- `internal/app`: shared orchestration, retrieval, embeddings, and optional ingest.
- `internal/project`: lightweight Project model (`id`, `name`, `description`) and ID validation.
- `internal/memory`: durable memory (`note`, `decision`, `reference`), batch changes, and simple memory links.
- `internal/graph`: canonical node/edge structures and Typed Personalized PageRank.
- `internal/material`, `extract`, `resolve`: optional local file discovery (documents and source code), fact extraction, and relationship resolution for `ingest <path>`.
- `internal/store`: SQLite persistence, FTS5 indexing, and forward-only migrations.
- `internal/ollama`, `openai`, `credential`: optional embedding providers and AES-GCM encrypted credential storage.

Dependencies point inward. Provider, transport, filesystem, and SQLite details
stay outside the core domain. Small interfaces live beside their consumers.

## Projects and memory

Projects are lightweight named namespaces (`id`, `name`, optional `description`)
created explicitly with `purpory project add`. Active project selection follows:
`--project <ID>` > `PURPORY_PROJECT_ID` > saved default (`purpory project use <ID>`)
> single registered project. Multiple registered projects without a default
return an ambiguity error.

Memory stores stable topic-first dot keys, kinds (`note`, `decision`,
`reference`), optional `value` and/or `source` (at least one required), content
hashes, and immutable version history. Manual batches validate expected hashes
and apply atomically. Simple directed links (`memory_links`) connect existing
memory keys with a relation label (`related_to` by default) and are cleaned up
automatically when a memory is deleted.

## Retrieval

`query` combines SQLite FTS5 (`search_fts` with BM25), substring/exact fallback,
optional cosine similarity from stored embeddings, and direction-aware Typed
Personalized PageRank over memory links and optionally ingested relations.
Results return 1-step recall with key/label, kind, value/content, and source.
`get <key>` loads a single memory along with its links (or falls back to an
ingested node).

With the same database snapshot and embedding response, retrieval is
deterministic. Embeddings retain bounded timeouts and fall back cleanly to
FTS5/graph retrieval when unavailable.

## Optional ingestion (`ingest <path>`)

`purpory ingest <path>` explicitly scans one file or directory via plain
filesystem traversal without inspecting parent `.git` directories. It supports
both documents (Markdown sections, plain text, YAML, JSON) and source code (Go
AST and declaration patterns for Python, JS/TS, Java, Kotlin, Rust), updates
`search_fts` atomically under a project revision check, and never deletes or
rewrites durable memories or memory links.

## Embeddings and persistence

Embedding is the sole global model binding (`provider`, `model`, `dimensions`).
Vectors are isolated by the complete binding identity. Explicit `embed` fills
missing/stale vectors; durable memory writes refresh affected vectors when a
provider is configured.

Provider endpoints and AES-GCM encrypted API keys live in global SQLite state
with a sibling `purpory.db.key` (`0600`). Environment overrides stay
process-local.

Migrations are forward-only (`001` through `028`). Historical migration files
remain solely to upgrade existing databases safely. Maintenance bounds each
memory's version history (keeping the original plus newest 99 revisions),
removes orphan embeddings, and runs SQLite `VACUUM`.
