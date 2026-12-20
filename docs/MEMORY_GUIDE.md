# Purpory Memory Guide

Purpory is a domain-neutral project-memory CLI. Whether you are running
investment research (such as Vestmora memos and theses), building software,
operating services, or tracking personal projects, the same small set of
primitives keeps both humans and AI agents aligned.

---

## 1. AI Session 3-Step Protocol

Follow this loop in every AI session so context stays accurate without bloating
prompts or creating duplicate keys.

### Step 1 — Session Start (Load Map & Recall)
1. **Scan the compact index** (pinned items first, then decisions, then recent updates):
   ```sh
   purpory remember --list --brief
   # or narrow by prefix, trust status, kind, pin state, or limit:
   purpory remember --list --brief --prefix thesis --status verified --kind decision --pinned --limit 10
   ```
2. **Query durable memory before searching raw files**:
   ```sh
   purpory query "cash flow margin"
   purpory query --verified "risk limit"
   # Skip ingested files (--memory-only) or skip embeddings (--no-embed) for low-latency lookup:
   purpory query --memory-only --no-embed --json "cash flow margin"
   ```

### Step 2 — During Work (Inspect Constraints & Relations)
Use `get <key>` before relying on a key decision or thesis (pass `--depth 2..5` for multi-hop `lineage`):
```sh
purpory get thesis.nvda.moat
purpory get thesis.nvda.moat --depth 2 --json
```
Check the logical flags returned by `get` and `query`:
- **`contradictions`**: One or more memories linked via `contradicts` hold
  opposing evidence or constraints (including `source` and `updatedAt` when present). Read them before drawing conclusions.
- **`supersededBy`**: A newer memory replaced this one via `supersedes`. Follow
  the replacement key instead of acting on historical text.

### Step 3 — Session End (Write Explicitly & Link)
Never infer durable memory automatically from chat transcripts. Write only
explicit, reusable facts or decisions:
```sh
# New memories start as `draft` by default:
purpory remember thesis.nvda.margin --kind decision \
  --value "Gross margin holds above 70% while Blackwell ramps." \
  --source "reports/2026-q3-nvda.md"

# Read multiline/quoted values from stdin without shell escaping:
cat <<'EOF' | purpory remember thesis.nvda.margin --value-stdin
Gross margin holds above 70% while Blackwell ramps.
EOF

# Or apply multiple memories and links atomically in one NDJSON batch (file path or - for stdin):
purpory remember --batch - <<'EOF'
{"key":"thesis.nvda.margin","kind":"decision","value":"Gross margin holds above 70%.","verified":true}
{"key":"risk.nvda.margin","kind":"note","value":"Initial yield pressure could compress margin."}
{"op":"link","fromKey":"risk.nvda.margin","toKey":"thesis.nvda.margin","relation":"contradicts"}
EOF

# Promote once verified (or pass --verified directly when already verified):
purpory remember thesis.nvda.margin --verified

# Protect core invariants from accidental overwrites or deletion:
purpory remember thesis.nvda.margin --pin

# Record logical structure (any label, plus native contradicts / supersedes):
purpory link risk.nvda.margin thesis.nvda.margin --relation contradicts
```
Omitting `--kind` when updating an existing key preserves its existing kind (only new keys default to `note`). Every command accepts `--json` either globally (`purpory --json ...`) or on the subcommand (`purpory <cmd> --json ...`), and empty list outputs serialize as `[]`.
Check `similarKeys` in the `remember` JSON output. If Purpory surfaces an
existing key covering the same topic, update or supersede that key instead of
creating near-duplicates.

---

## 2. Key Naming & Prefix Conventions

Use **topic-first, dot-separated keys** (`<domain>.<topic>.<aspect>`):

| Domain | Examples |
| --- | --- |
| Investment / Research | `thesis.nvda.moat`, `risk.nvda.china`, `metric.nvda.fcf`, `checklist.earnings` |
| Software Development | `arch.storage.sqlite`, `policy.api.auth`, `decision.ci.release`, `bug.sqlite.lock` |
| Operations / Personal | `ops.backup.schedule`, `runbook.db.restore`, `policy.budget.monthly` |

### Choosing `--kind`
- **`decision`**: Active rules, commitments, investment theses, architectural choices.
- **`note`**: Observations, facts, checklists, risks, explanations.
- **`reference`**: Pointers to external documents, URLs, reports, or specifications (`--source` alone or with `--value`).

### Preventing Key Fragmentation
- Check `purpory remember --list --brief --prefix <area>` before inventing a new top-level prefix.
- Watch `similarKeys` returned by `purpory remember`: up to 3 overlapping existing keys are suggested automatically.

---

## 3. Trust Status, Pin Protection & Logical Relations

### Trust Status (`draft` / `verified`)
- Every newly saved memory defaults to **`draft`** unless `--verified` is passed.
- Promote an existing memory with `purpory remember <key> --verified` (sets `status = verified` and refreshes `updatedAt`).
- Editing the value, source, or kind of a `verified` memory without `--verified` automatically resets it to **`draft`** so unreviewed edits are never mistaken for verified truth.
- Filter recall strictly to verified memories with `purpory query --verified "..."`.

### Pin Protection (`--pin` / `--unpin` / `--force`)
- Pin core rules, constraints, or primary theses:
  ```sh
  purpory remember policy.risk.limit --pin
  ```
- Pinned memories receive a ranking boost in `query` (respecting `--verified`) and sort first in `remember --list --brief`.
- Once pinned, **modifying content/source/kind, unpinning (`--unpin`), or deleting (`--delete`) a pinned key is rejected unless `--force` is passed**.
- Non-destructive promotion (`purpory remember <key> --verified`) is allowed without `--force`.

### Universal Logical Relations
`purpory link` accepts any custom `--relation` string (`related_to` by default;
other labels like `depends_on` or `supports` work as standard links), and
Purpory natively interprets two universal logical relations across `get` and `query`:

1. **`contradicts`** (`A contradicts B`, symmetric on read):
   - Meaning: `A` and `B` represent opposing evidence, counter-arguments, or conflicting constraints.
   - Behavior: Reading or querying either `A` or `B` directly attaches
     `contradictions: [{key, kind, summary, status, source?, updatedAt?}]` so neither side is missed.
2. **`supersedes`** (`B supersedes A`):
   - Meaning: Newer memory `B` replaces older memory `A` while keeping `A` for audit/history.
   - Behavior: `get A` and `query` mark `A` with `supersededBy: ["B"]`, and `query`
     applies a steep ranking penalty (`0.15x`) to `A` so `B` consistently surfaces first.

---

## 4. Multi-Agent Project Selection Principles

Purpory resolves the active project in this exact priority order:

1. **`--project <ID>`** (highest priority, explicit per-command)
2. **`PURPORY_PROJECT_ID`** (process-local environment variable)
3. **Nearest regular `.purpory` file** walking upward from the current working directory (first non-empty, non-`#` line; directories like `~/.purpory/` are skipped and `.git` is never inspected)
4. **Global default project** (`purpory project use <ID>`, stored in SQLite `settings`)
5. **Single registered project** (auto-selected only when exactly one project exists)

### Rules for Concurrent Agents
- **Avoid `purpory project use <ID>` in automated or multi-agent workflows.**
  `project use` mutates shared SQLite state; two agents working on different
  projects will race and overwrite each other's active project.
- **Prefer `--project <ID>` or `PURPORY_PROJECT_ID`** in scripts, tool wrappers,
  and agent prompts.
- **Use a 1-line `.purpory` marker file** inside a project workspace directory
  when multiple agents share that folder:
  ```text
  # Purpory project ID for this workspace
  vestmora-research
  ```
- Projects without any local folder remain first-class: omit `.purpory` and pass
  `--project <ID>` or `PURPORY_PROJECT_ID`.
