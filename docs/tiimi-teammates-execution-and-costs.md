# Tiimi: teammates, execution, issue types, and costs

Research date: 17 November 2026. Companion to [the product-depth specification](tiimi-product-depth.md). This is a researched recommendation, not an implementation or a claim that an integration has been tested. User-established requirements include humans and agents as teammates, human-task story points, custom fields, token forecasts, and token costs.

Implementation sequencing and acceptance criteria are now consolidated in the [complete build plan](tiimi-build-plan.md), with [technology research](tiimi-stack-research.md), the [theme marketplace specification](tiimi-theme-marketplace.md) and a [ticket-sized backlog](tiimi-implementation-backlog.md).

## Recommendation

Tiimi should own the engineering work record: who requested work, who is accountable, what may execute, what happened across attempts, what it consumed, and whether the result was accepted. Integrate with existing harnesses first. Make execution accessible from Tiimi through supported adapters, while the harness remains responsible for the model conversation, tools, and runtime. A separate built-in runner can follow demonstrated demand.

This distinction matters commercially. Linear already supports agent delegation. Paperclip already models agent identities, human responsibility, execution and budgets. T3 Code already has orchestration and usage accounting. A notebook board with agent avatars and token totals would overlap substantially with existing products. The hypothesis to validate is that Tiimi makes mixed human–agent engineering work easier to plan, continue, review, and account for across tools.

## 1. Where people and agents belong

Change the proposed top-level **Agents** tab to **Teammates**, containing **People** and **Agents**. Put runtime and tracker connections under **Settings → Connections**. Keep running work accessible from each issue and an activity/run view. A model provider, a runtime connection, an agent teammate, and a running session are different objects.

- **Person:** workspace identity, role, team/project access, availability and review queue. Hosted teams later add invitation, acceptance, removal, and transfer of responsibility.
- **Agent teammate:** stable identity, name, role, capabilities, human steward, permitted projects, and default execution profile. Changing its model should not erase its work history.
- **Execution profile:** harness/connection, environment, preferred provider/model, instructions reference, supported permissions, concurrency and budget policy. Freeze the effective profile revision on each attempt.
- **Connection:** an authenticated route to a harness or tracker. One T3 connection can support several agent teammates; it is not itself a teammate.
- **Run/session:** one concrete execution, with external identifiers and provenance. A temporary subagent normally appears beneath its parent attempt, rather than automatically becoming a permanent workspace member.

The local Mac release creates the current person automatically and permits local agent setup without an account. Real multi-person invitations belong to the shared-workspace release; a contact entered locally must not be presented as an active collaborator. Identity should have a stable ID independent of email and display name. Deactivate identities without deleting authorship or review history.

**Add agent flow:** choose a name/role → select or connect a harness → select environment and execution defaults → set project access and human steward → verify advertised capabilities → save. Support attaching an existing session as well as creating a configured teammate. A detected executable is only a setup suggestion; it does not prove authentication or launch support.

The same actor model should support human and agent authorship. Authenticate the actor independently of fields in a tool request. Local imported observations can carry weaker attribution, visibly marked, rather than impersonating verified teammate actions. A description saying an agent has admin privileges cannot confer them. UI, CLI, API and MCP share the same access checks.

## 2. Execution: integration first, control only where supported

There are two integration directions:

1. **Agents use Tiimi.** CLI/MCP operations let a running agent read a brief, create an issue, claim work, ask a question, record a handoff, and submit evidence.
2. **Tiimi uses a harness.** An adapter attaches a session or, when supported and authorized, launches, follows, resumes, or cancels execution.

MCP supplies tools and context exchange; adding an MCP server does not itself supply a runner, reliable cancellation, or a task scheduler. ACP provides agent/client session interaction, but capabilities and versions still have to be negotiated. [MCP architecture](https://modelcontextprotocol.io/docs/learn/architecture), [ACP session setup](https://agentclientprotocol.com/protocol/v1/session-setup).

### What the T3 source actually establishes

Inspected `pingdotgg/t3code` at `9830b857dea6aa402af0bcbaa77601e2284300d5`:

- Its [orchestration MCP documentation](https://github.com/pingdotgg/t3code/blob/9830b857dea6aa402af0bcbaa77601e2284300d5/docs/orchestration-v2/orchestrator-mcp-server.md) describes an authenticated app-owned endpoint, capability discovery, threads, delegated tasks, waiting, cancellation, and scoped provider-session credentials.
- Its [issue toolkit](https://github.com/pingdotgg/t3code/blob/9830b857dea6aa402af0bcbaa77601e2284300d5/apps/server/src/mcp/toolkits/issues/tools.ts) includes creating, reading, updating, commenting on and linking issues. Agent ticket creation already belongs in this ecosystem.
- Its [tracker registry](https://github.com/pingdotgg/t3code/blob/9830b857dea6aa402af0bcbaa77601e2284300d5/apps/server/src/issue/IssueTrackerRegistry.ts) composes git-host issue drivers and a standalone Linear driver. This is not evidence of an existing Tiimi tracker driver.
- Its [usage contract](https://github.com/pingdotgg/t3code/blob/9830b857dea6aa402af0bcbaa77601e2284300d5/packages/contracts/src/usage.ts) already distinguishes provider-reported, model-priced and unpriced costs, token categories, and missing/partial sources.

These are promising integration surfaces, not proof of a working external Tiimi connection. The [HTTP MCP server](https://github.com/pingdotgg/t3code/blob/9830b857dea6aa402af0bcbaa77601e2284300d5/apps/server/src/mcp/McpHttpServer.ts) has authentication and authorization boundaries; do not reuse another session's ephemeral credential. A compatibility spike must establish supported external authentication, available tools, run identifiers, event/reconnect behavior and usage access for the installed version. **Spike results (2026-11-19, T3 0.1.9): see [T3 compatibility](tiimi-t3-compatibility.md)**; two statements above were corrected by it: on the installed version `t3_thread_launch` does accept a `clientRequestId`, and `t3_thread_read` is not read-only.

### Proposed release order

**Mac alpha:** connect or attach existing developer-run sessions using tk hooks/CLI and supported context tools. Show the originating harness and an open-in-harness action where a valid link exists. Publish exact support per adapter. Merely assigning an agent does not silently launch a process.

**Next:** a deliberate **Run in T3** action, once the compatibility spike passes. Revalidate readiness and acquire the Tiimi claim, then dispatch through T3 and bind its returned environment/thread/run IDs to the attempt. Handle a lost dispatch response without blindly creating a second run. Release or recover claims after failed starts and stale sessions.

**Later:** a durable dispatch queue and selected direct runners. Tiimi can decide which ready issue to dispatch; T3 retains ownership of its child runs, conversations and worktrees. Two schedulers must not independently restart the same attempt. Hosted always-on execution is a separate release and operating responsibility.

Each adapter advertises **observe, launch, resume, cancel, usage, permission enforcement, budget enforcement** separately. Assignment, launch, cancellation and acceptance are separate actions. A requested cancellation remains pending until acknowledged; a successful process can propose completion but cannot bypass the configured review policy.

## 3. Agents should create tickets from the first release

Creation is a normal teammate capability. An agent finding a reproducible bug should create a linked Bug with evidence. An agent breaking down approved work should create actionable child tasks. It should not have to hide every finding in a comment and wait for a person to copy it.

Preserve **creator**, **reporter/source**, **accountable owner**, **current executor** and **reviewer** separately. Creator attribution is durable even when the issue is reassigned. Record the originating issue and attempt, evidence links, proposed priority and the creation operation ID.

Recommended policy:

- New discoveries enter **Triage**, visible in the backlog intake view; they are not silently committed to the current sprint or dispatched.
- Authorized decomposition of an existing issue may create children directly inside that scope. Inherit project/access restrictions and parent context, then validate each child's own execution requirements. Parent authority does not expand the agent's permissions or spending limit.
- Agents may suggest priority and dependencies. Project policy controls who can promote Urgent work, commit sprint scope, change budgets, or accept results. Normal authorized ticket creation needs no extra approval ceremony.
- Search for likely duplicates and allow linking an existing issue. An idempotency key prevents duplicate writes on retry; it does not detect two independently worded reports of the same bug.
- Preserve a reason when triage rejects, merges or defers a report so the same agent does not repeatedly recreate it.

The current local `tk new` path already creates issues, but its model defaults to Todo, Medium and the local agent. It lacks the proposed typed creator, intake policy, parent/source-run provenance and retry-safe creation contract. Backend support must remain explicit; the Paperclip bridge's current limitations do not imply the upstream API lacks creation.

## 4. Types, hierarchy and priority

Jira's documented default hierarchy separates Epic, standard work such as Story/Task/Bug, and Subtask. Linear uses a smaller issue-property model with label categorization and five priority choices. Use the useful distinctions while keeping Tiimi's defaults compact. [Jira work types](https://support.atlassian.com/jira-cloud-administration/docs/what-are-issue-types/), [Linear issue properties](https://linear.app/docs/issue-property).

| Default type | Meaning in Tiimi | Typical result |
|---|---|---|
| Epic | Larger outcome containing executable work; spans sprints | A capability delivered through accepted children |
| Story | A user-visible outcome | Working behavior and acceptance evidence |
| Task | Engineering, maintenance or operational work | A concrete change or artifact |
| Bug | A discrepancy between expected and observed behavior | Reproduction, fix and regression evidence |
| Spike | Bounded investigation that reduces uncertainty | Findings, decision, evidence and follow-up work |

**Subtask is a relationship, not a competing description of the work.** A child can still be a Bug or Task. Keep the first-release nesting bounded: optional Epic → work item → child work item. Store parent relationships and reject cycles. Dependencies such as “blocked by” remain a separate graph. A Project organizes a broader delivery effort and can contain several epics or standalone issues. A milestone is a checkpoint, not an executor.

Do not create separate Human Task and AI Task types. Any executable type can be assigned to either. Documentation/refactor/chore can initially be Task templates or labels. Later custom types should map to a stable execution/container category and declare field rules; arbitrary custom fields should not redefine hierarchy or authorization.

Apply required human story points to **executable leaf work before Ready/commitment**. A human accountable owner on an agent task does not trigger that rule. Epic estimates are rollups. Once a Story becomes a container, split any remaining implementation into a child; do not count both parent and child estimates. Agents receive a brief, validation plan and supported execution policy instead of mandatory story points. Human tasks can also accrue tokens from AI assistance.

Priority defaults: **Urgent, High, Medium, Low, Unprioritized**. Unprioritized means not assessed, not least valuable. Draft/triage may be unprioritized; Ready requires an explicit choice. Keep a manual rank within each priority. Keep bug severity, due date, implementation risk and business value distinct. Urgent does not bypass dependencies, access, claims or review. Agents should select eligible work by the team's priority/rank policy, not merely whichever task appears cheapest.

## 5. Token estimates and cost are core fields

Show five distinct concepts in issue detail:

| Field | Meaning |
|---|---|
| Token forecast | Expected cumulative task usage, preferably a low/likely/high range with assumptions |
| Cost forecast | Expected model cost for that forecast, given the execution profile and rate-card version |
| Recorded usage | Observed input, output and cache tokens across attributable attempts |
| Recorded cost | Provider-reported cost or API-equivalent estimate, with source and coverage |
| Budget policy | Allowed consumption and the action taken when a threshold is reached |

For v1, allow a manual estimate, an explicitly labeled agent proposal, or **Unknown**. Store author/method, confidence, date, brief revision, profile/model and assumptions. Do not force agents or people to invent a token number to make an issue ready. With sufficient comparable history, suggest ranges by task type, repository, harness and model. Assess calibration against actual results before presenting statistical confidence.

Token-counting APIs estimate the input to a request. They cannot determine in advance how many future tool calls, retries, review returns or conversations a task will require. A task's cumulative usage may exceed its context window many times. If using a remote counting service, make that data transfer explicit; offline planning can use local heuristics or manual estimates. [Claude token counting](https://platform.claude.com/docs/en/build-with-claude/token-counting).

Keep the original planning forecast and revisions. During execution distinguish **remaining forecast** from **estimate at completion = observed so far + expected remaining**. On model changes, revise the forecast without repricing historical usage under the new model. Never convert human story points directly into tokens, dollars or duration.

### Accounting rules that prevent misleading reports

- Store raw provider usage and pricing provenance. Price requests with their actual model, date and applicable tiers before aggregation. `tk/cost.go` already follows this direction; its `estimated` status describes retrospective rate-card pricing, not a pre-run task forecast.
- Keep fresh input, cache reads/writes and output distinct. Normalize provider semantics before totals. For example, T3's contract explicitly says reasoning tokens are already included in output; do not add them again.
- ACP's `usage_update.used/size` represent current context occupancy, not lifetime consumed tokens. Its optional cumulative cost can use currencies or credits. Do not interpret an absent value as zero or every amount as USD. [ACP usage updates](https://agentclientprotocol.com/protocol/v1/prompt-turn).
- Deduplicate across ingestion paths: tk and T3 may observe the same underlying provider session. A connector-specific event ID alone is insufficient; map source/session/request identities and prefer one canonical observation, preserving alternatives for audit.
- Count failed/retried attempts and delegated child runs. Avoid summing a parent's inclusive usage and its children again. If one session covers several issues, use explicit boundaries or allocation; unresolved usage remains unattributed instead of being fully charged to every issue.
- API-equivalent dollars are not a subscription invoice or remaining subscription quota. Distinguish provider-reported, rate-card-estimated, unpriced and partial values; actual billing is separate when available. The current tk and [T3 usage documentation](https://github.com/pingdotgg/t3code/blob/9830b857dea6aa402af0bcbaa77601e2284300d5/docs/user/usage.md) already recognize this distinction.
- Roll up issue usage to epic/project/sprint without double counting. Sprint reports should distinguish consumption incurred during the time window from lifetime consumption of its issues. Record execution and review waiting time separately from tokens.

Budget v1 can warn per issue/project/agent. An observing connector cannot guarantee a hard spending stop. Supported managed adapters can refuse new work and request cancellation or stop at a defined boundary; delayed usage and in-flight requests can still overshoot. Display which metric the policy governs, its window and its real enforcement capability. Reliable multi-run caps later need shared admission/reservation accounting, not only a progress bar.

Compact board cards should show an optional usage/cost chip or budget warning. Put forecast assumptions, token categories, attempts and billing provenance in issue detail. This preserves the notebook aesthetic without making large boards visually noisy.

## 6. What Paperclip adds to the competitive picture

Inspected `paperclipai/paperclip` at `ca34aca77750a143dfc637c96769d64f9b14cbdb`, in addition to the earlier Plane/Huly/Vibe Kanban/Beads research:

- Its [agent schema](https://github.com/paperclipai/paperclip/blob/ca34aca77750a143dfc637c96769d64f9b14cbdb/packages/db/src/schema/agents.ts) separates identity/role, adapter configuration, capabilities, lifecycle, permissions and budget fields.
- Its [issue schema](https://github.com/paperclipai/paperclip/blob/ca34aca77750a143dfc637c96769d64f9b14cbdb/packages/db/src/schema/issues.ts) includes human or agent assignment, human or agent creation, responsible human, parent and origin-run references, review policy and execution state. Therefore mixed authorship and human responsibility are not unique Tiimi inventions.
- Its [budget service](https://github.com/paperclipai/paperclip/blob/ca34aca77750a143dfc637c96769d64f9b14cbdb/server/src/services/budgets.ts) checks admission against scoped policies, observes spend, returns reservation information and queues enforcement. This reinforces the difference between recording cost and actually controlling execution.

This was targeted source inspection, not a runtime audit or a complete feature comparison. It does not establish that Paperclip lacks engineering planning. Tiimi's intended emphasis is a lightweight local engineering workflow where the person chooses their harness and retains a useful tracker even when no agent is running. Validate that distinction with users before building a second orchestration platform.

## 7. Concrete next build sequence

1. **Domain and contracts:** actors, memberships, issue type/parent, creator/owner/executor/reviewer, triage/readiness, attempts/external bindings, usage events, forecasts and budget policies. Stable core fields plus the already-proposed typed custom fields.
2. **One local workflow:** add an agent → create a Story → let it create a linked Task/Bug → triage/assign → attach a real session → record usage and handoff → human reviews → accepted result. Include a human-executed task with required points in the same project.
3. **T3 compatibility spike:** verify external authentication and installed-version capabilities; attach/read a run, exercise launch/cancel/recovery only in an explicitly chosen test task, and prove no duplicated usage. Report unsupported controls honestly.
4. **Planning and reporting:** sprint snapshots with human point capacity, agent concurrency/budget and review capacity; actual-versus-forecast history with missing coverage visible.
5. **Hosted teams:** invite/accept, scoped identities, authoritative shared claims, sync/conflict handling and notifications. OAuth is the entry point, not the collaboration model.

Before launch, exercise disconnected sessions, retried creates, a failed attempt, a model switch, an agent-created duplicate and a human review rejection. These are acceptance scenarios for future implementation; no integration tests or competitor test suites were run as part of this research.
