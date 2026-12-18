# Repository rules

Read `docs/CONVENTIONS.md`, `docs/ARCHITECTURE.md`, and `docs/MEMORY_GUIDE.md` before changing code.

Purpory is a domain-neutral project-memory CLI for both knowledge/research
workflows and software development. Durable memory storage and recall (`project`,
`remember`, `get`, `link`, `query`) with trust states (`draft`/`verified`),
`pin` protection, and universal logical relations (`depends_on`, `contradicts`,
`supersedes`) are the core; local file/code ingestion (`ingest <path>`) and
embeddings (`embed`, `model`) are optional capabilities.

- Preserve simplicity, consistency, and extensibility, in that order.
- Keep the core Project, memory, link, and retrieval models domain-neutral and
  independent of local directories, Git, or programming languages.
- Shared product behavior belongs in `internal/app`, not the CLI entry point.
- `ingest` owns observed file knowledge only. It must never delete or rewrite
  durable memories or memory links.
- Never infer durable memory from transcripts; durable memory and link changes
  require explicit writes.
- Search for an existing implementation before adding one.
- Prefer the Go standard library.
- Do not add `common`, `utils`, `types`, or `interfaces` packages.
- Declare small interfaces in the package that consumes them, only when a real
  second implementation or test seam exists.
- Run `go fmt ./...`, `go vet ./...`, and `go test ./...` after Go changes.
