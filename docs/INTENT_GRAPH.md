# Memory graph and retrieval

전체 아키텍처는 [Architecture](ARCHITECTURE.md)에 정리되어 있다.

## Model

Purpory stores durable memories (`decision`, `note`, `reference`) as active
nodes in the project's canonical graph and connects them through explicit
`memory_links` (`from_key --relation--> to_key`). When a user optionally runs
`purpory ingest <path>`, extracted document sections and source declarations are
stored as `owner=observed` nodes alongside durable memories without overwriting
or deleting durable data.

## Retrieval

`purpory query` ranks active nodes using Typed Personalized PageRank seeded by:

1. SQLite FTS5 BM25 matches (`search_fts` over label, source, and content)
2. Substring/exact key and text matches (for dot-separated keys and CJK queries)
3. Optional embedding cosine similarity top-k (Ollama or OpenAI-compatible)

Linked memories and ingested structural relations propagate relevance through
Typed PPR. Results are returned in 1 step with value/content and source so both
human users and agents can act immediately, and `purpory get <key>` inspects a
single memory with all of its direct links.
