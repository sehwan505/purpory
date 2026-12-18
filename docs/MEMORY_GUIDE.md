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
   # or narrow to one area:
   purpory remember --list --brief --prefix thesis
   ```
2. **Query durable memory before searching raw files**:
   ```sh
   purpory query --scope memory "cash flow margin"
   purpory query --scope memory --kind decision --verified-only "risk limit"
   ```

### Step 2 — During Work (Inspect Dependencies & Constraints)
Use `get <key>` before relying on a key decision or thesis:
```sh
purpory get thesis.nvda.moat
```
Check the logical flags returned by `get` and `query`:
- **`prerequisiteUpdated: true` / `staleDependencies`**: An upstream memory linked
  via `depends_on` was updated more recently. Re-check this memory, then either
  update it or run `purpory remember --confirm <key>`.
- **`contradictions`**: One or more memories linked via `contradicts` hold
  opposing evidence or constraints. Read them before drawing conclusions.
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

# Promote once verified (or pass --verified directly when already verified):
purpory remember --confirm thesis.nvda.margin

# Protect core invariants from accidental overwrites or deletion:
purpory remember thesis.nvda.margin --pin

# Record logical structure:
purpory link thesis.nvda.margin macro.gpu_demand --relation depends_on
```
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
- Query `--prefix <area>` or `--list --brief --prefix <area>` before inventing a new top-level prefix.
- Watch `similarKeys` returned by `purpory remember`: up to 3 overlapping existing keys are suggested automatically.

---

## 3. Trust Status, Pin Protection & Logical Relations

### Trust Status (`draft` / `verified`)
- Every newly saved memory defaults to **`draft`** unless `--verified` is passed.
- Promote an existing memory with `purpory remember --confirm <key>` (sets `status = verified` and refreshes `updatedAt`) or `purpory remember <key> --verified`.
- Editing the value, source, or kind of a `verified` memory without `--verified` automatically resets it to **`draft`** so unreviewed edits are never mistaken for verified truth.
- Filter recall strictly to verified memories with `purpory query --verified-only "..."`.

### Pin Protection (`--pin` / `--unpin` / `--force`)
- Pin core rules, constraints, or primary theses:
  ```sh
  purpory remember policy.risk.limit --pin
  ```
- Pinned memories receive a ranking boost in `query` (while strictly respecting `--scope`, `--kind`, `--prefix`, and `--verified-only` filters) and sort first in `remember --list --brief`.
- Once pinned, **modifying content/source/kind, unpinning (`--unpin`), deleting (`--delete`), or applying a batch (`--batch ... --apply`) that touches a pinned key is rejected unless `--force` is passed**.
- Non-destructive confirmation (`purpory remember --confirm <key>`) is allowed without `--force`.

### Three Universal Logical Relations
`purpory link` accepts any custom `--relation` string (`related_to` by default),
and Purpory natively interprets three universal relations across `get` and `query`:

1. **`depends_on`** (`A depends_on B`):
   - Meaning: `A` relies on premise/assumption `B`.
   - Behavior: Whenever `B.updatedAt > A.updatedAt`, `get A` and `query` mark `A`
     with `prerequisiteUpdated: true` and `staleDependencies: ["B"]`.
   - Resolution: Review `A`, update it if needed, or run `purpory remember --confirm A`.
2. **`contradicts`** (`A contradicts B`, symmetric on read):
   - Meaning: `A` and `B` represent opposing evidence, counter-arguments, or conflicting constraints.
   - Behavior: Reading or querying either `A` or `B` directly attaches
     `contradictions: [{key, kind, summary, status}]` so neither side is missed.
3. **`supersedes`** (`B supersedes A`):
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
