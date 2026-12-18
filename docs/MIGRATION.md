# Migration scope

Reference implementation: `../purpory-python` at upstream `main`.

## Keep

- standalone Go CLI workflows centered on durable memory storage and recall:
  `project`, `remember` (including version history and atomic batch edits),
  `get`, `link`, `query`, `embed`, `model`, `maintenance`, and `version`
- optional explicit local ingestion (`ingest <path>`) for both documents
  (Markdown, text, YAML, JSON) and source code without requiring Git or a
  project directory
- SQLite persistence with FTS5 indexing, forward-only migrations, and optional
  Ollama and OpenAI-compatible embeddings

## Deliberately removed

- Wails desktop application, React frontend, and desktop-only observation/graph APIs
- Codex/Claude hooks (`preflight`, `session-end`), `integration` installers, and Hermes Python adapter
- automatic Git/worktree project discovery (`Project → Resource → View → Session`), `setup`, `update`
- `prepare`, `session`, `path`, `review`, `explore` (undo/checkpoint engine), `explain`
- automatic transcript inference, background workers, generated clarification,
  model-decision audit/feedback, and generation-only providers
- legacy MCP graph server, graph-database exporters, and analysis-only commands
