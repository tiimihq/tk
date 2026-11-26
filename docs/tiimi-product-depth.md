# Tiimi: human–agent engineering workspace

Research and design baseline: 17 November 2026. Status: recommended product specification, not implemented functionality. The notebook visual direction is agreed; the policy and release boundaries below are recommendations except where explicitly identified as user decisions.

Continued research: [teammates, execution integrations, agent-created tickets, issue taxonomy, token forecasts and costs](tiimi-teammates-execution-and-costs.md). That companion adds T3 Code and Paperclip source inspection and specifies the next release decisions in greater detail.

Implementation now follows the [complete build plan](tiimi-build-plan.md), including the [current stack comparison](tiimi-stack-research.md), [theme marketplace specification](tiimi-theme-marketplace.md) and [ordered backlog](tiimi-implementation-backlog.md). The build plan supersedes this document's earlier release sequencing: the public Mac release includes a working curated theme marketplace, and Wails v3 is the recommended shell subject to P0 verification.

## 1. Decision in one paragraph

Build an open-source, local-first Mac engineering tracker where humans and agents work on the same projects, issues, and delivery goals. The durable unit is the issue; execution attempts, handoffs, checks, and review decisions belong to it. Human execution requires story points before commitment; agent execution requires a structured, validated brief. Both need an accountable owner and explicit acceptance. Start with developer-controlled agents that already run locally, using tk/tkd; introduce managed execution only where its controls actually work. Teams come later through an invite-only hosted service. The notebook is the product's recognizable visual identity, not its functional limit.

## 2. Research method and limits

Reviewed current official Linear and Jira documentation, then inspected selected source files in four public repositories at pinned commits. Followed domain definitions into cycle-transfer, claim/readiness, custom-attribute creation, execution, and queue behavior. Inspected representative Beads contract tests. This is a targeted architectural review, not a full repository audit or hands-on comparison of deployed products. Competitor test suites were not run. Feature availability can differ between source, hosted editions, and release versions. No market-size or willingness-to-pay claim is established by this work.

| Source | Snapshot inspected | Focus |
|---|---|---|
| Plane | `d375721c24486cf1dbb6464d5308811adb92daf6` | Issue schema, cycles, carryover snapshots, property extension surface |
| Huly | `a1dd19d4f7699e8b8d9e0dbeb610c7884b6255bc` | Tracker types, dependencies, custom attributes |
| Vibe Kanban | `3f095f0186f6e68d67143d38b02da2238f6524d8` | Tasks/issues, execution workspaces, sessions, processes, follow-up queues, approvals |
| Beads | `8cdfa796a8f571266f2687f8b80365cbe26a943d` | Ready-work query, atomic claims, leases, retry semantics, contract tests |

## 3. What the market already offers

### Linear: coherent work structure and increasingly native agents

Linear's [conceptual model](https://linear.app/docs/conceptual-model) separates issues, team workflows, projects, and cycles. Its [cycles](https://linear.app/docs/use-cycles) provide recurring time boxes independent of releases. [Insights](https://linear.app/docs/insights) follows the issue population in a view, making filtered reporting part of the work context.

Crucially, [assignment and delegation](https://linear.app/docs/assigning-issues) already preserve human ownership while an agent executes. [Coding sessions](https://linear.app/changelog/2026-06-11-coding-sessions) include cloud execution with Claude Code and Codex. Therefore “agents are teammates” and “issues linked to agents” are important product principles, but not sufficient competitive claims.

**Take:** coherent objects, fast views, contextual analytics, separation of responsibility and execution. **Our proposed emphasis:** local ownership, continuity across developers' existing agent sessions, transparent execution evidence, and an approachable native desktop experience. Do not claim Linear lacks local integrations or agent orchestration.

### Jira: configurable process and explicit delivery accounting

Jira's [column configuration](https://support.atlassian.com/jira-software-cloud/docs/configure-columns/) supports status mapping and column constraints. Its [sprint lifecycle](https://support.atlassian.com/jira-software-cloud/docs/enable-sprints/) explicitly handles incomplete work at completion. Its [velocity chart](https://support.atlassian.com/jira-software-cloud/docs/view-and-understand-the-velocity-chart/) distinguishes original commitment from completed estimates, rather than silently rewriting initial scope. [Custom field configuration](https://support.atlassian.com/jira-software-cloud/docs/customize-an-issues-fields-in-team-managed-projects/) offers extensibility.

Jira also documents an [Agents dashboard](https://support.atlassian.com/jira-software-cloud/docs/use-the-agents-dashboard/) connecting adoption to delivery metrics. We should not position Tiimi against a fictional Jira with no agent support.

**Take:** explicit workflow rules, typed fields, WIP visibility, preserved sprint history. **Avoid in our first release:** many interacting field schemes, arbitrary workflow scripting, enterprise portfolio administration. This is a deliberate scope choice, not a claim that those capabilities are useless.

### Open-source findings from code

**Plane — durable work structure.** The [Issue model](https://github.com/makeplane/plane/blob/d375721c24486cf1dbb6464d5308811adb92daf6/apps/api/plane/db/models/issue.py) contains parent relationships, nullable estimates, status references, external identifiers, multiple assignees, typed issue relations, and activity with old/new values and actor attribution. Creation uses a project-specific transactional lock for sequence allocation. [Cycle](https://github.com/makeplane/plane/blob/d375721c24486cf1dbb6464d5308811adb92daf6/apps/api/plane/db/models/cycle.py) includes a progress snapshot. [Transfer logic](https://github.com/makeplane/plane/blob/d375721c24486cf1dbb6464d5308811adb92daf6/apps/api/plane/utils/cycle_transfer_issues.py) captures distributions and completion data before moving incomplete cycle membership.

Lesson: changing today's issue membership must not rewrite yesterday's delivery record. Also, UUID identity and human-readable issue numbering are different concerns. The inspected [extended-properties hook](https://github.com/makeplane/plane/blob/d375721c24486cf1dbb6464d5308811adb92daf6/apps/web/hooks/use-workspace-issue-properties-extended.tsx) is empty and the [property-values type](https://github.com/makeplane/plane/blob/d375721c24486cf1dbb6464d5308811adb92daf6/packages/types/src/issues/issue-property-values.ts) is a generic record. These do not prove a complete community-edition custom-field engine; do not infer product parity from type names.

**Huly — custom fields are schema objects.** [Attribute definitions](https://github.com/hcengineering/platform/blob/a1dd19d4f7699e8b8d9e0dbeb610c7884b6255bc/foundations/core/packages/core/src/classes.ts) describe type, owning class, defaults, index behavior, requiredness, and automation-only attributes. The [creation UI](https://github.com/hcengineering/platform/blob/a1dd19d4f7699e8b8d9e0dbeb610c7884b6255bc/plugins/setting-resources/src/components/CreateAttribute.svelte) creates model attributes with stable generated names; available editors follow attribute types. [Tracker interfaces](https://github.com/hcengineering/platform/blob/a1dd19d4f7699e8b8d9e0dbeb610c7884b6255bc/plugins/tracker/src/index.ts) include milestones, issue relations, estimation, remaining time, and time reports.

Lesson: extensible fields need stable identity, types, validation, editors, filtering, and automation access. A bag of labels or arbitrary JSON is not enough. Huly's human-time fields are evidence of its model, not a recommendation to measure agents in person-hours. The reviewed creation path does not establish how every server-side rule is enforced.

**Vibe Kanban — the closest workflow competitor in this sample.** The local [Task model](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/db/src/models/task.rs) is distinct from [Workspace](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/db/src/models/workspace.rs), which records branch/container state and a task link. A [Session](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/db/src/models/session.rs) belongs to a workspace and identifies an executor. [ExecutionProcess](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/db/src/models/execution_process.rs) independently tracks process status, reason, exit code, and timestamps. The newer [Issue API type](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/api-types/src/issue.rs) has parent issues, priority, status IDs, dates, and extension metadata. It would be misleading to assess the whole product from the small local Task struct alone.

The [follow-up queue service](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/services/src/services/queued_message.rs) stores one replaceable message per session in an in-memory map. This specific queue is not a durable task scheduler. Its [approval service](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/services/src/services/approvals.rs) distinguishes pending/completed outcomes and validates question answers versus tool decisions.

Lesson: issue, execution environment, conversation session, process, and approval cannot be collapsed into one task status. Tiimi's proposed durable execution queue must survive restarts; a follow-up text box is a separate feature. Vibe Kanban already combines local execution and a board, so neither is unique to Tiimi.

**Beads — machine-operable coordination.** [Ready-work SQL](https://github.com/gastownhall/beads/blob/8cdfa796a8f571266f2687f8b80365cbe26a943d/internal/storage/sqlbuild/ready.go) applies dependency-blocking, status, deferral, actor, and metadata/label filters. [Claim-next](https://github.com/gastownhall/beads/blob/8cdfa796a8f571266f2687f8b80365cbe26a943d/internal/storage/issueops/claim_next.go) claims and hydrates the winning row in the same transaction. [Claim implementation](https://github.com/gastownhall/beads/blob/8cdfa796a8f571266f2687f8b80365cbe26a943d/internal/storage/issueops/claim.go) uses compare-and-swap, handles same-actor retries, returns structured conflicts, records activity, and grants a lease. [Contract tests](https://github.com/gastownhall/beads/blob/8cdfa796a8f571266f2687f8b80365cbe26a943d/backend/conformance/ready_claimer_contract.go) check validation, empty queues, and returned post-claim state; they explicitly do not claim to establish the full racing-writers property.

Lesson: “agent-friendly” requires safe machine operations, not merely an MCP wrapper. Readiness and claims must agree; retries must not duplicate work; stale workers need recovery. For Tiimi, add human responsibility and review rather than copying Beads' assignee semantics unchanged.

The inspected roots identify Plane as AGPL-3.0, Huly as EPL-2.0, Vibe Kanban as Apache-2.0, and Beads as MIT. This review borrows architectural lessons; no competitor source was copied into Tiimi.

## 4. Market position: what we can honestly differentiate

Initial customer hypothesis: Mac-based independent developers and small product teams doing repeated work across humans and more than one coding agent. They need lightweight engineering planning but lose context between execution sessions and reviews. This remains a hypothesis to validate.

Proposed positioning: **A local engineering workspace where your people and coding agents share work, context, and evidence.**

| Candidate advantage | Assessment | Proof needed |
|---|---|---|
| Agent teammates | Already offered elsewhere; necessary model | Clear execution/ownership and attribution |
| Kanban + local agents | Direct overlap with Vibe Kanban | Better daily planning/review workflow |
| Dependencies and resumable work | Overlap with Beads and other tools | Reliable cross-tool continuation on real tasks |
| Tokens/cost per issue | Useful, not unique | Accurate attribution and honest coverage |
| Open-source local Mac app | Useful adoption/privacy preference; not a moat by itself | Offline usefulness, clean install, portable data |
| Notebook appearance and themes | Memorable identity and distribution hook | Retention after the novelty wears off |
| Human–agent planning with typed readiness, durable handoffs, and review evidence | Most promising combined product hypothesis | Less coordination and re-explanation than the user's existing setup |

Do not market story-point omission, a theme marketplace, or a generic AI assistant as the main advantage. The meaningful outcome is: pick a suitable task, run it without collision, resume it without reconstructing context, and review it without hunting through terminal logs.

## 5. Product model to settle now

### Roles and identities

- **Assignee/executor:** human or agent teammate doing the work. The UI must make agent assignment first-class.
- **Accountable owner:** human responsible for the outcome; can differ from executor. For local solo use, defaults to the current user.
- **Reviewer:** human or policy-selected reviewer. Default release policy requires human acceptance.
- **Agent identity:** a configured teammate, with capabilities and provider/tool preferences. Distinct from a model name and from a particular running process.
- **Run/session:** a concrete attempt with its executor, tool/model, context revision, worktree/repository, timings, results, and usage provenance.

A human using an AI coding assistant remains a human-executed issue unless execution is explicitly delegated. Record assistance in runs without silently changing responsibility or the estimate policy.

### Durable objects

Workspace → team → projects/milestones and issues. Local mode creates a default team without requiring organization setup. Issues may belong to one project and one current sprint; historical membership is retained. Issue → attempts → sessions/checks/artifacts/handoffs/review decisions. Dependencies form a typed graph separate from parent/subtask structure.

Recommended issue types: Epic (container), Story, Task, Bug and Spike; subtask is a parent relationship. Keep creator attribution separate from current ownership and execution. Human estimates apply to executable leaf work; parent rollups must not double count children. Manage people and agents in a top-level Teammates view, with runtime connections in Settings.

Keep separate: custom-field definitions/values; workflow statuses with stable categories; readiness results; execution leases; usage events; audit events; repository/remote bindings. A board is a saved query plus layout configuration, never a second issue database.

### Two state machines

Issue lifecycle: **Draft → Ready → In progress → In review → Done**, plus Canceled. Triage is an intake state for unassessed discoveries, including agent-created reports. Backlog is the view of uncommitted work; use a backlog category if a project needs it. Blocked is a reason-bearing condition, not a synonym for “agent stopped.”

Run lifecycle: **Queued → Starting → Running → Waiting for input → Succeeded / Failed / Canceled / Interrupted**. A successful process may only propose completion. Accepting evidence advances the issue. A rejected review creates another attempt while preserving prior evidence. Pausing a session does not automatically reset the issue to Todo.

### Conditional requirements

Confirmed direction: humans and agents are teammates, and human-executed work needs story points. Recommended enforcement moment: before Ready or sprint commitment, rather than blocking quick draft capture.

| Field/rule | Human executor | Agent executor |
|---|---|---|
| Outcome, priority, accountable owner | Required before Ready | Required before Ready |
| Story points | Required before Ready/commitment | Not required; preserve imported/history values separately |
| Acceptance criteria | Required | Required, structured enough to validate |
| Dependencies | Explicit; known blockers surfaced | Unresolved blockers exclude automatic claim |
| Execution context | Relevant links/docs | Required task-specific context package |
| Repository/base revision | When needed | Required for coding tasks; other task types use other context |
| Validation plan | Expected evidence | Checks/commands or explicit human verification steps |
| Permissions/tool profile | Existing human access | Explicit supported execution policy |
| Budget/timeout | Optional | Defaults from policy; display whether limits are enforceable |
| Handoff and results | Supported | Durable, linked to attempt and evidence |

Human→agent reassignment retains estimate history, revalidates agent prerequisites, and releases the previous execution claim. Agent→human reassignment requires a human estimate before recommitment; preserve runs and evidence. Never convert points to tokens or dollars. Mixed issues use separately assigned subtasks; avoid adding parent estimates to child estimates in capacity totals.

## 6. Custom fields: useful extension, not a substitute for the model

Ship a small typed field system: text, number, boolean, date, single-select, multi-select, URL. Include stable field IDs, display names, project/workspace scope, defaults, descriptions, archive state, and versioned options. Keep reference/person types for a follow-up unless first-launch use requires them.

Policies express conditional requirements such as `executor.kind == human AND transition == ready -> story_points required`. Other examples: a security task requires a risk level; an agent coding task requires repository and validation plan. Evaluate the same rules in desktop, CLI, and future MCP/server writes. Return structured missing-field errors and suggested corrections to agents.

Agents need schema discovery: field ID/type, legal enum values, meaning, edit permissions, required conditions, and schema revision. Human renaming a label must not break an agent tool call. Unknown fields from imports should be preserved and marked unmapped, not guessed. Archive fields without deleting historical values. Type changes require migration, not reinterpretation.

Keep ownership, dependencies, attempts, approvals, evidence, and usage as core typed objects. An arbitrary field named “approved” must never grant execution permission. Do not build an arbitrary rule-script engine or spreadsheet formula language for v1.

## 7. Planning when humans and agents work together

Support continuous Kanban and optional sprints on the same issue set. A sprint has a goal, dates, selected scope, original commitment snapshot, changes, and closing decisions.

Show three independent planning dimensions:

1. **Human commitment:** estimated points for human-executed leaf work, grouped by assignee. Points are team-relative, not a universal speed score.
2. **Agent execution:** eligible queued tasks, dependency chains, available supported runners, concurrent-run limits, repository contention, permissions, and budget alerts.
3. **Review capacity:** queued reviews, age, responsible reviewers, and a configurable WIP threshold.

Ready-to-run is derived from prerequisites. A task can be planned but not dispatchable. Show the precise reasons: missing brief, dependency unresolved, executor unavailable, claim held, required approval pending. Policy can pause new managed runs when the review queue is full; existing developer-controlled sessions cannot be reliably stopped by a passive observer.

At sprint start, snapshot scope and human estimates. During the sprint, record scope/estimate/executor changes. At closure, choose backlog/next sprint for unfinished work; preserve the closed sprint's report. Do not present issue-count completion as effort completion or token budgets as delivery forecasts.

## 8. Agent-operable contracts

Recommended core operations: discover schema, create/search/link issues, query eligible work, read brief, claim, heartbeat, record progress, request input, submit handoff, attach evidence, propose completion, review/accept, release claim. Expose them through one Go service contract shared by desktop and CLI; an MCP adapter can follow the same contract.

- Transactional claim, revision precondition, expiring lease, structured conflict response.
- Retry-safe operation IDs for notes, completion, and usage ingestion.
- Durable queued work and restart recovery; no “running forever” after a crash.
- One default exclusive execution claim per issue; parallel experiments require explicit attempts and isolated worktrees.
- Revalidate prerequisites at claim time; a stale board is not authority.
- Brief version frozen per run; important scope changes trigger acknowledgement or a new attempt.
- Cross-agent handoff carries accomplished work, next steps, failed approaches, code references, checks, and unresolved questions. A resume summary does not guarantee provider conversation portability.
- Capability disclosure per adapter: observe, launch, resume, cancel, enforce policy, capture usage. Disable unsupported controls rather than pretending success.

## 9. Analytics worth shipping

| Metric | Definition and guardrail |
|---|---|
| Accepted throughput | Distinct issues accepted in period; split by task type/execution mode; reopenings visible |
| Human commitment | Original vs final human points; scope changes separate; never combine with agent tasks as points |
| Cycle time | First work start to acceptance, with reopened intervals documented; show median/distribution when data suffices |
| Review delay | Submission to first review response, plus current waiting age; wall time is not reviewer effort |
| Rework | Review-returned attempts and reopenings, with explicit denominator |
| Agent reliability | Attempts succeeded/failed/interrupted and acceptance outcome; process success is not task quality |
| Usage | Input/output/cache tokens by supported provider/model; estimated dollars with pricing revision and missing coverage |
| Forecast accuracy | Original and revised token/cost forecasts versus attributable usage; show assumptions, unknown estimates and coverage; never convert story points to tokens |
| Cost per accepted issue | All attributable attempts, including failed/reworked attempts; incomplete usage visibly flagged |
| Handoff continuity | Whether work resumes without manual context reconstruction; combine instrumentation with user feedback |

Collect append-only, attributed events from day one, even when a chart ships later. Capture status/assignment/estimate changes, readiness failures, claims, run transitions, reviews, scope membership, and usage IDs. Keep baseline and final scope separate. Avoid model leaderboards and causal “AI productivity gains” from incomparable tasks. No invented ETA until there is enough relevant history to calibrate it.

## 10. Release depth and sequence

### Foundation and first vertical slice

Versioned local SQLite store; migrate existing JSON safely with backup and rollback. Implement actor identities, issue/executor/owner, workflow categories, attempts, event history, typed fields, and readiness validation. A desktop UI, CLI, and agent must observe the same state and rules.

Deliver: create → assign human or agent → validate readiness → start/claim → interrupt → handoff/resume → submit evidence → human accepts or returns for changes. Test both human estimation and agent prerequisites. This slice is more valuable than many shallow pages.

### Mac public alpha

- Local-first no-account app; projects and milestones; search; keyboard navigation; compact board/list; filters; basic bulk editing; dependencies and subtasks; archive/restore; import/export/backup.
- Human estimates and agent briefs; typed custom fields with bounded conditional requirements.
- Claude/Codex session attachment and handoff via current tk capabilities; publish exact support for other tools. Show launch/stop only for adapters that genuinely support them.
- Reviews and evidence links; usage totals, separate pre-run token/cost forecasts (manual/proposed/unknown initially), budget alerts and simple delivery history. Recorded API-equivalent cost is distinct from actual billing.
- Basic optional sprint planning with start/close/scope snapshots and separate human/agent summaries.
- Theme tokens and local theme import, plus the notebook default. Community directory can follow; executable extensions and a marketplace are separate products.
- Signed/notarized packaging, update/uninstall paths, accessibility, reliable migrations, recovery and data export.

No fake persistence, simulated telemetry, or demo-only control can be presented as implemented in a public build. The HTML mockup is explicitly a visual/interaction baseline.

### After repeated local use

Managed execution queue for supported tools, worktree setup, verified cancellation, capability-based routing, durable approvals, stronger dashboards, reusable project/task templates, deeper GitHub issue/PR linking. Build the reliable observed-session path before promising a universal agent orchestrator.

### Invite-only teams

Browser sign-in and secure desktop connection; workspace membership/roles; project permissions; shared actor identities; centrally authoritative claims; attributed activity and review notifications; sync/outbox/reconciliation; schema migration compatibility; shared reports; retention and billing. Personal data stays local unless explicitly moved/shared.

Auth alone is not the teams product. Offline clients may edit drafts but cannot independently claim globally exclusive shared work without an explicit reservation/authority scheme. Define conflict semantics before implementing sync. Reuse FocusBae patterns only after reviewing their current implementation against these requirements.

## 11. Fit with the current Tiimi code

The current `tk/README.md` and `tk/session.go` are newer than parts of `docs/product-strategy.md`: multiple per-folder sessions and Codex usage support now exist. Do not repeat the older document's one-global-session limitation as current fact.

`tk/backend_local.go` still stores a small locked JSON model with agent assignment, comments, and cost events. It does not supply this richer owner/executor/field/sprint domain. `tk/backend.go` provides a useful adapter boundary, but today's `finish(handoff)` semantics can reset a task to Todo; Product 2 needs independent run pause and issue workflow transitions. Evolve the contract with compatibility adapters rather than forcing all external trackers to acquire Tiimi-specific semantics.

Prefer reusing the existing Go business logic behind a local desktop bridge. React/Tauri is still a candidate shell, not a requirement established by competitor research. Final shell choice needs a small packaging/keychain/daemon/update spike. Do not fork a large competitor application just to obtain a board or field editor.

## 12. Decisions and validation before committing the whole roadmap

Already established by the user: Mac first, local/open source, teams invited later, notebook appearance, humans and agents as teammates, human-task estimates, extensible fields, real planning and analytics.

Recommended defaults to settle next:

1. Human estimates become mandatory at Ready/commitment, while draft capture remains fast.
2. First release observes/attaches developer-run sessions; managed queue execution is a subsequent capability unless proven cheaply by a supported adapter.
3. One human owner, one current human-or-agent executor, separate attempts; split parallel work into subtasks or explicit experiments.
4. Manual acceptance by default; later scoped automation only with explicit evidence rules.
5. Kanban continuously; sprints optional. Name the UI tab Sprints initially, since that is the user's terminology.
6. SQLite + shared Go domain for local truth; no team sync bolted onto raw file copying.
7. Core fields plus typed user extensions; custom fields never replace execution permissions or lifecycle objects.
8. Theme files first, marketplace later.

Suggested validation: recruit 5–8 Mac-based developers using multiple agents, including current Linear/Jira and Vibe Kanban/Beads users. Observe existing task→execution→review workflows before asking feature questions. Run real work for two weeks: human task, delegated task, interrupted continuation, failed attempt, dependent pair, and review return. Record coordination time, lost context, attribution corrections, accepted results, and voluntary repeated use. Ask what users would stop using, and whether shared history/review justifies paying. Stars and waitlist signups measure interest, not replacement readiness.

**Go/no-go hypothesis:** users return because Tiimi reduces coordination and makes human–agent work trustworthy. If they only like its appearance or usage report, narrow the product accordingly instead of racing to Jira parity.
