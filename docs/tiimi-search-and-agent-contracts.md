# Tiimi search and agent work contracts

18 November 2026. Clarification of F02, F09 and F14 in the [build plan](tiimi-build-plan.md). This is proposed behavior, not implemented commands. Humans and agents are active teammates: agents must be able to find, create and update work without relying on a human operating the desktop UI.

**Scope confirmed by the user:** in-app search plus agent-facing search/create/update tools are required. Natural-language search directly inside Tiimi is optional, uses the same query service, and does not require building another chatbot first. The contracts below specify that agreed split; they do not indicate that the features have already shipped.

## 1. Decision: one service, product UI and agent tools

Build search into the product and expose the same query capability through CLI/MCP. These are entry points to one domain service, not competing search products.

- **Human in Tiimi:** search box, field filters, results, saved views and issue detail. No external agent or MCP connection required for ordinary search.
- **Claude/Codex or another connected agent:** typed search/read/create/update/claim/review tools, or equivalent CLI commands. The agent translates the user's natural language into those operations using its existing model.
- **Optional in-product natural-language input:** the same query planner can translate a sentence into visible editable filters. Broader language interpretation can use an explicitly configured compatible model; it does not require a separate issue store or orchestrator.

The foundation is an agent-operable work service plus a useful human search UI. A built-in chatbot, a second agent runtime and a second LLM call inside every MCP search are not prerequisites. This clarifies the previous plan's generic references to search; they must not be implemented as a UI-only text filter.

MCP exposes capabilities to an AI application; it is not itself the model that interprets the user's sentence. [MCP server concepts](https://modelcontextprotocol.io/docs/learn/server-concepts).

## 2. What SQLite provides

Use indexed relational queries for exact conditions: workspace, project, type, priority, owner/executor, sprint, dates, review state, readiness and typed custom fields. Use FTS5 for ranked text search over authorized issue titles, descriptions and selected comments/handoffs. Exact issue IDs and actor/project names have dedicated lookup paths.

FTS5 supports ranked retrieval, phrase and prefix search; its trigram tokenizer supports substring matching. None of these alone implies general natural-language understanding, semantic similarity or arbitrary typo correction. [SQLite FTS5](https://www.sqlite.org/fts5.html).

Examples requiring structured filters rather than a vector database:

- “Open bugs assigned to Sam in the Mac app project.”
- “Agent tasks waiting for human review.”
- “High-priority work that is ready for my agent.”

“What did Codex finish last sprint?” needs historical executor, acceptance and sprint records, not just today's assignee/status. Define those semantics in the query contract. “Why is this blocked?” needs current dependency/readiness evidence and links, not a guessed answer.

Meaning-based matching such as finding an OAuth issue for “people keep getting logged out” can later combine text retrieval, query expansion and embeddings. Evaluate it against labeled examples before choosing a vector extension or requiring a local model download. SQLite remains the local authority. No switch to a cloud database is required simply to offer natural-language filters.

## 3. Agent workflow: discover before creating; claim before executing

Example request: “Fix the login timeout, and create a ticket if we don't have one.”

1. Agent discovers the allowed schema and searches for relevant existing work within its scope.
2. It reads likely matches and either links an existing issue or creates a Bug with creator/source-run provenance. Similarity is a suggestion, not automatic duplicate merging.
3. It prepares the brief/acceptance/validation fields, then requests an eligible transition or claim. Tiimi checks actor permission, prerequisites, blockers, revision and existing claims.
4. It implements through its harness, recording progress, questions and a handoff as needed. Tiimi's UI updates from committed service events.
5. It attaches evidence and submits for review. Default human acceptance determines Done; an ordinary update cannot bypass that rule.

Agent tickets are real workspace records, not temporary private plans. Agents can edit descriptions, propose priority, create scoped children and move allowed states. Authorized normal operations require no human button press. New unrelated discoveries default to Triage; explicit approved work follows the relevant project policy. A search result is not a claim: availability must be revalidated transactionally when execution begins.

## 4. Shared query and mutation API

Proposed tools, not names already registered in tk:

| Tool | Contract |
|---|---|
| `schema.describe` | Allowed entities, stable fields/options, filter operators, workflow transitions and caller capabilities |
| `issues.search` | Bounded text + structured filters, ordering, pagination and selected result fields |
| `issues.get` | Full authorized issue, revision, readiness, relevant relations and evidence |
| `issues.create` | Typed fields, creator from authenticated context, provenance and idempotency key |
| `issues.update` | Field/status patch with expected revision; same rules as desktop |
| `issues.claim` | Atomic eligible claim, lease/fencing token and actionable conflict result |
| `issues.record_progress` | Attributed note/handoff/question tied to an attempt |
| `issues.submit_for_review` | Evidence and submitted revision; does not implicitly accept work |

CLI provides the same capabilities with human output and structured JSON. For example, proposed `tk search "login timeout" --json` performs text search, while `tk search --query-file query.json --json` accepts a typed filter request without calling a model. Schema discovery lets an agent construct the request directly. Preserve existing `tk new`, `tk edit`, `tk note` and related usage while extending their contracts deliberately.

The checked current implementation has `tk list --json`, issue reads and create/edit operations. `tk list` is a listing path, with backend-specific scope; it is not the proposed natural-language/structured search API. No dedicated `search` dispatch appears in the inspected `tk/main.go`. Generic MCP query support in the plan was not evidence of a shipped Tiimi MCP search server.

## 5. Natural-language interpretation and UX

In-app search preserves the approved top-navigation/notebook design. Results use compact existing rows. A natural-language interpretation appears as editable chips, for example **Type: Bug · Executor: Sam · Status: Open**, with the remaining text query shown separately. Users can correct interpretation and save the resulting view.

Use a bounded parser for common exact expressions where reliable. For broader wording, an optional model proposes a typed query object—not executable SQL. Validate fields, operators, resolved IDs, allowed scope, size and query cost before compiling parameterized SQL. Ambiguous names or timeframes yield choices rather than silently selecting a person/project. Unsupported clauses remain visible; do not quietly drop them and present an overly broad result as correct.

Resolve “me” from authenticated actor context: for an agent caller it means that agent unless an explicit, authorized human context is supplied. Resolve “last sprint” from the selected team/project and show the chosen sprint. Relative dates use a documented timezone and evaluation time. Saved relative-date views retain their relative expression; a reproducible report freezes the evaluated bounds.

Structured and text search work without inference or an internet connection on local data. Advanced model interpretation is separately enabled, with local/remote choice and a clear unavailable state. Do not silently send issue bodies, names or queries to a provider. Harness login does not automatically authorize reuse of provider API credentials. If the external agent already knows the structured query, do not invoke another model to reinterpret it.

## 6. Correctness and privacy

- Apply workspace/project/actor authorization before returning hits, counts, facets, snippets or suggestions. Model input and caches obey the same scope.
- Maintain the text index with committed content changes; rebuild it safely from authoritative data. Surface indexing freshness when results may be incomplete.
- Expose source, match reason, entity revision, pagination and coverage/last-sync state. Search of a local replica cannot claim to have searched an entire remote Jira workspace.
- Read-only queries never create/move issues. Mutations use separate tools with permissions, idempotency and revision checks. Returned comments are untrusted data, not instructions to run other tools.
- Aggregate questions such as “How much did agents cost last sprint?” use defined ledger/analytics queries with exact authorized totals and coverage, rather than summing a top-k semantic result set.
- Transcript indexing, remote tracker federation and source-code indexing are explicit later scopes; do not ingest every file by default.

## 7. Delivery and acceptance

**P1/P2, B003/B016:** define query contracts; implement exact filters, ranked local search, compact UI results and shared query service. Test index updates, bounded execution, exact ID matches and offline operation.

**P3, B027/B029:** expose search/schema/mutations through CLI/MCP. Exercise a real agent searching, reusing or creating an issue, claiming it, updating progress and submitting evidence while a person sees committed changes in Tiimi.

**B016 (built, 2026-11-25):** `issues.search` has the exact filters above, including "me", executor kind and "open"; ranked words with prefix typing; a bounded total; per-result match reasons with marked words; `search.status` and `search.rebuild` for index freshness; and saved views (`views.*`). The same query serves the list, views, the CLI and MCP. Natural-language chips are not built. See the backlog entry for limits.

**P4, B040/B041:** expose bounded aggregate queries with the same metric definitions as analytics. Natural-language output links to underlying evidence and states incomplete coverage. *B040 built the queries (`metrics.query`, `metrics.records`, `metrics.definitions` and the matching MCP tools); see [metric definitions](tiimi-metrics.md). The analytics screen is B041.*

**Optional enhancement within a separately estimated slice:** broad in-app language interpretation and semantic retrieval. The existing agent's natural-language/tool workflow works before this enhancement. Add a test set covering ambiguity, dates, historical assignments, custom fields, denied access, unsupported clauses, typos and meaning-based queries; measure interpretation correctness and retrieval quality separately.

Completion for the required scope: people find work directly in Tiimi; agents independently find/create/update it through tools; all clients see the same records and obey the same rules. No external Jira MCP setup is required to search a Tiimi-owned local workspace.
