# Tiimi — complete product build plan

Version 1 · 17 November 2026 · Ready to start implementation.

18 November clarification: [search and agent work contracts](tiimi-search-and-agent-contracts.md) specifies one search/query service for the product UI, CLI and MCP. Agents search/create/update work directly; a separate in-app chatbot is not required.

**Confirmed by the user, 18 November:** in-app search and agent-facing search/create/update tools are required release scope. Natural-language search directly inside Tiimi is an optional enhancement using the same query service. It is not a release blocker or a prerequisite for agents to manage tickets. No separate chatbot is required.

This plan consolidates the agreed direction and turns remaining recommendations into explicit implementation defaults. It covers the local open-source Mac app, humans and agents working together, engineering planning, token/cost tracking, the appearance-extension marketplace, and the invite-only hosted team product. Features below are planned unless the existing-code inventory explicitly says otherwise. The approved look is final; this plan does not reopen it.

Read alongside [technology research and decisions](tiimi-stack-research.md), [theme marketplace specification](tiimi-theme-marketplace.md), and the [ordered implementation backlog](tiimi-implementation-backlog.md). Earlier rationale remains in [product depth](tiimi-product-depth.md) and [teammates/execution/costs](tiimi-teammates-execution-and-costs.md). Where release sequencing differs from the earlier documents, this plan takes precedence: in particular, the public Mac release includes a functioning curated theme marketplace.

## 1. Product and scope commitments

Build a real engineering tracker where a person and an agent share projects, issues, acceptance criteria and delivery goals. An issue remains useful across models, harnesses, attempts and reviewers. The local app must work offline without signup; collaboration is an explicit shared-workspace mode. Launch Mac first, open source. Hosted teams begin with a waitlist and invitations.

### Established direction

- Approved warm notebook UI, compact cards, top navigation, tactile buttons, restrained stickers and readable typography.
- Engineering planning: board/list, backlog, projects, epics, dependencies, optional sprints, review and analytics.
- Human and agent identities; agents can create issues as teammates.
- Story points required for human-executed work, enforced at Ready/commitment. Agent execution uses a structured brief and readiness rules.
- Typed custom fields and conditional validation.
- Token forecasts, recorded usage, cost forecasts, recorded cost and budgets, with honest provenance.
- Harness integrations, including T3 as a target. Execution controls only when an adapter supports them.
- Theme/appearance extensions and a VS Code-like browse/install/update marketplace experience.
- Hosted web/team access with secure browser sign-in, membership, permissions and synchronized work.

### Implementation defaults

One accountable human owner, one current executor, and an explicit reviewer per executable issue. Parallel work is split into children or explicit isolated attempts. Successful execution proposes completion; acceptance is a separate review decision. Epics contain work and roll up results. Unknown forecasts remain unknown. Agent creation of a new discovery goes through Triage by default.

There is no mandatory hosted dependency for local data, installed themes, CLI operation or offline review. The initial marketplace is free community distribution. A general executable plugin host, paid-theme commerce, mobile clients, enterprise portfolio planning and hosted always-on compute are separate expansion items, not prerequisites silently included in this release estimate.

## 2. Freeze the visual baseline

Reference: [tiimi-agent-first-v1.html](../design/tiimi-agent-first-v1.html). SHA-256: `f696d63b8089b0ae465e8ebaa580da533a9e42b3591d363f884daf862ea04b7a`. (The copy the plan was made from, `cf50c6eb…`, used a real person's first name as sample data; before publishing, that name was replaced with a placeholder. Nothing else changed.) Keep the file as a sample-data design fixture. Production components are built from its visual rules, not by shipping its demo JavaScript or fake counts.

| Element | Fixed design rule |
|---|---|
| Shell | Warm cover/header and cream paper content; native Mac window controls; top workspace navigation |
| Palette | Paper `#fff8e8`, cover `#e5d5b9`, ink `#493426`, muted ink `#79664e`, line `#dfd1b8`, card `#fffdf5` |
| Accents | Note `#f9e7b1`, blue `#afd7df`, rose `#f0ccba`, sage `#d7dfb9`; semantic roles and accessibility variants |
| Typography | Caveat for display headings/logo; DM Sans for work content; Space Mono for IDs/compact controls; bundle locally |
| Buttons | Raised outline and short solid lower shadow; visible pressed/focus/disabled/pending states |
| Cards | Compact paper cards, restrained irregular corners, short title preview, small metadata; no giant issue stickers |
| Column titles | Small handwritten accent/short underline, not a large decorative line |
| Decoration | Stickers in controlled project/header/empty-state slots; reduced-decoration preference |
| Density | Compact default for engineering work, comfortable option; details progressively disclosed |
| Layout | No replacement left sidebar; issue inspector may use a right detail pane or focused page |

Navigation: **Issues · Backlog · Projects · Sprints · Reviews · Analytics · Teammates**. Header utilities: workspace switcher, search/command palette, capture, inbox/activity and Settings. Settings contains Fields & rules, Connections, Appearance/Themes, Data/backup, Updates and—when shared—Members/access and billing. Teammates replaces the mockup's narrower Agents label without changing the aesthetic.

For narrower windows, horizontally scroll/collapse top tabs into More; do not wrap them into an unpredictable multi-row navbar or introduce a left navigation rail. A board scrolls horizontally with bounded column widths. List view remains available for dense work. Maintain scroll and selected issue on route changes.

The reference uses small demo text. Preserve the font roles and proportions, while establishing readable production sizes and hit areas, text scaling, contrast and focus. Record approved accessibility adjustments as token changes, not a visual redesign. All new surfaces must use the same component system.

## 3. Stack and architecture to build

**Recommendation: Wails v3 stable + Go + React/TypeScript/Vite + SQLite; Go API + Supabase PostgreSQL/Auth/Storage for teams.** Wails v3.1.0 is the verified baseline as of this research, with current stable multi-window and updater support. Tauri v2 is the fallback if the packaged-app verification gate fails. Detailed evidence, alternatives and limitations are in [stack research](tiimi-stack-research.md).

| Responsibility | Owner |
|---|---|
| Components, interactions, local visual state | Shared React UI |
| Desktop windows, menus, notifications, secure native integration | Thin Wails application layer |
| Commands, validation, claims, review, usage/accounting | Shared Go application/domain packages |
| Local durable state and change feed | Single local Go service with SQLite |
| CLI and agent operations | Clients of the same domain service |
| Model/tool execution | Connected harness, bound to a Tiimi attempt |
| Shared workspace authority | Hosted Go API and PostgreSQL |
| Identity / object storage | Supabase services through scoped integration |
| Theme assets and catalog | Independent appearance registry; no workspace access |

Desktop and CLI must see the same durable state. There is one store authority per local workspace and one authority for a hosted workspace. A renderer cache, tracker import, harness session or board is never an independent source of issue truth. External trackers remain usable through Product 1; adopting Product 2 must not break that path.

The current Git root is `tk/`. Preserve it and its history; extract the existing `package main` behavior into reusable packages in small changes. Keep CLI compatibility while adding desktop, shared UI and schema packages. The surrounding workspace's docs/design files need a deliberate version-controlled home; do not create an accidental outer repository. See the proposed directory structure in the stack document.

## 4. Feature specification and acceptance

Every feature includes persistent state, empty/loading/error/offline behavior, keyboard access, and relevant CLI/agent parity. A mockup control does not count as completion. The phases referenced below are defined in section 8.

### F01 — First launch, workspaces and local setup · P1–P2

**UI:** notebook welcome sheet: Create local workspace, Import existing tk data, Open workspace. Name, issue prefix and optional repository folder; current person created automatically. Local status visible in the header. Optional Connect an agent follows setup and can be skipped.

**Behavior:** stable workspace IDs, one default team, multiple projects; remember last open workspace. Personal/shared distinction is explicit. Local setup requests no cloud account. Data location, backup/export and optional CLI installation are discoverable. Warn if opening an incompatible/newer schema and offer safe recovery/export.

**Acceptance:** launch without internet, create an issue, quit/reopen and recover it. Import does not alter the original until a validated replacement exists. Switching workspaces cannot leak filters, credentials or mutations across them.

### F02 — App shell, navigation, search and capture · P0–P2

**UI:** reproduce the frozen top shell and tabs; command palette, compact global search, keyboard-help sheet, quick-capture window and contextual actions. Use the same raised buttons and paper sheets throughout.

**Behavior:** keyboard command registry with editable shortcuts, focus-scoped actions, native menus, copy issue link/ID and safe app deep links. Search issues, titles/descriptions and identifiers locally through the same typed query service exposed to agents; combine ranked text with project/actor/type/status/sprint/date/custom-field filters. Saved views preserve query, grouping, sort and visible fields. External agents translate natural language into these tools; richer in-app natural-language interpretation is an optional query-planning layer with editable filters, not a requirement to connect Jira MCP or run a second model for every query. Global shortcut is optional and reports conflicts. See [search contracts](tiimi-search-and-agent-contracts.md).

**Acceptance:** capture, exact filters and text search work offline without a model; UI and agent queries return equivalent authorized results for the same actor/query. Missing/ambiguous filters are surfaced rather than guessed. No shortcut fires while typing in an editor unintentionally. A valid deep link opens the right workspace/issue; unknown or inaccessible links show a safe state. Keyboard users can reach all actions.

### F03 — Issues board and list · P2

**UI:** compact paper cards and dense list rows; status columns with counts and short underline. Filters for project, sprint, type, priority, executor, owner, labels and custom fields. Card shows ID, title, priority, owner/executor and one compact run/review/cost signal; extra metadata is opt-in.

**Behavior:** create/edit/archive/restore, select/bulk-edit, persisted rank, grouping, configurable visible fields, drag between statuses and within rank. Keyboard Move to and reorder perform the same commands. WIP indicators and clear readiness failures. Virtualize large lists/columns without losing focus or drag accuracy.

**Acceptance:** moves persist after relaunch and are seen by CLI. Invalid transitions show missing prerequisites and leave no phantom card. Bulk actions return per-item outcomes. Rapid edits, concurrent updates and undo cannot silently overwrite a newer revision.

### F04 — Issue detail and content · P2–P3

**UI:** paper inspector/focused page, property rail, rich description, acceptance checklist, discussion, activity, children/dependencies, attempts/evidence and Usage tabs. Show creator, human owner, executor and reviewer without overloading a single avatar.

**Behavior:** autosaved drafts; explicit saved/saving/conflict/error feedback. Core properties include labels, optional due date and project/sprint links; bug severity and implementation risk have typed template fields independent of priority. Tiptap document schema with agent-readable Markdown/plain-text views, mentions/references, code blocks and attachments. Edits use revision checks. Local attachments have stable IDs/checksums, MIME/size validation and export inclusion. Remote images do not fetch silently from arbitrary description HTML.

**Acceptance:** interrupted edits recover; a failed save is not reported as saved. A CLI-created description renders correctly. Attachments survive backup/restore. Revisions preserve prior acceptance criteria used by a run. Editor schema changes have migrations.

### F05 — Types, hierarchy, priority and dependencies · P1–P3

**UI:** type/priority pickers with short definitions; parent breadcrumb and compact child list; dependency list with blocker reasons. Epics appear in project planning rather than masquerading as running agents.

**Behavior:** Epic, Story, Task, Bug and Spike defaults. Subtask is a relationship; bounded initial hierarchy is optional Epic → work item → child. Urgent/High/Medium/Low/Unprioritized; explicit rank within priority. Typed blocks/blocked-by, relates-to and duplicate links. Detect parent/dependency cycles and cross-workspace invalid links.

**Acceptance:** unprioritized drafts can be captured, Ready requires prioritization. Blocked work cannot be auto-claimed. Story/epic rollups do not double count child points or costs. Changing type revalidates relevant requirements while preserving history.

### F06 — Workflow and readiness · P1–P3

**UI:** editable statuses mapped to stable categories; a readiness panel lists actionable missing requirements. Separate issue state from run state and blocked condition. Fields & rules is a settings sheet.

**Behavior:** Draft/Triage/Ready/In progress/In review/Done/Canceled defaults. Project-specific names/order within supported categories. Human-executed leaf work requires points before Ready or sprint commitment. Agent work needs outcome, owner, context, acceptance, validation and supported execution policy. Coding tasks require repository/base context; noncoding tasks have relevant context instead.

**Acceptance:** UI, CLI and MCP reject the same invalid transitions with field IDs and reasons. A human owner on agent work does not trigger human estimation. Reassignment revalidates and safely releases old claims. Retiring a status requires mapping live issues; history remains intelligible.

### F07 — Typed custom fields and templates · P3

**UI:** create/edit field sheet with label, description, type, default, scope and bounded required-when rules. Fields appear in detail, filters and optional table columns. Task templates prefill useful briefs by type/project.

**Behavior:** text, number, boolean, date, select, multi-select and URL first. Stable field/option IDs, archived values retained, field versioning and import mapping. Conditional rules use a small declarative predicate set; no arbitrary scripts. Agents can discover schema/allowed values and explain validation failures. Later custom issue types map to stable container/executable categories.

**Acceptance:** rename does not break saved views or agent calls. Type changes require migration. Missing optional fields remain optional. Templates create independent issues and cannot grant access, approval or budget. All core field semantics stay typed outside custom JSON.

### F08 — Projects, epics and milestones · P2–P4

**UI:** notebook project cover with restrained sticker, objective, owner, target, health, milestones and linked work. Tabs for overview/issues/activity; project views reuse the issue components.

**Behavior:** project creation/archive, repository links, goals, epic membership, milestone targets and acceptance summaries. Projects may span sprints and contain standalone work. Health is explicit or clearly derived; no invented AI confidence. Project notes/documents use the bounded editor, without expanding into a general wiki product.

**Acceptance:** archived projects remain searchable/exportable. Changing a milestone does not rewrite closed sprint records. Every progress percentage has a visible denominator; task-count completion is not labeled effort completion.

### F09 — Backlog and triage · P2–P3

**UI:** ordered backlog list with Triage and Ready/Unscheduled filters, quick preview, duplicate linking and Add to sprint actions. New agent discoveries show author/source-run evidence compactly.

**Behavior:** capture freely, assess type/priority/owner, merge duplicate references, defer, reject with reason and prepare for readiness. Authorized agent decomposition creates scoped children; unrelated discoveries default to Triage. Committing or dispatching is a separate policy-controlled action.

**Acceptance:** retried creation returns the same issue for an operation ID. Independent duplicates can be merged without losing comments/evidence. An agent cannot commit new sprint scope merely by creating an issue.

### F10 — Sprints and mixed capacity · P4

**UI:** goal/date sheet, backlog-to-sprint planner, separate panels for Human points, Agent readiness/concurrency/budget and Review queue. Active sprint summary and close-sprint dialog; historical report has scope-change annotations.

**Behavior:** optional time boxes over the same issues; plan/start/change/close, original commitment snapshot, estimate/executor changes, carryover to backlog/next sprint and immutable closing summary. Human leaf points only; agent usage forecast is a separate measure. Review WIP can influence managed dispatch policy.

**Acceptance:** closing and carrying work does not rewrite the previous sprint. Mid-sprint reassignment has explicit accounting. A task can be planned but blocked from execution. Reporting distinguishes scope added/removed and work accepted after the close. Timezone/date boundaries are tested.

### F11 — People and agent teammates · P2–P3; shared membership P6

**UI:** Teammates → People/Agents, compact roster and detail sheets. Human pages show assigned work/reviews; agent pages show role, capabilities, connection, availability and attempt history. Add person becomes Invite in a shared workspace; local contacts are never shown as accepted members.

**Behavior:** persistent actor IDs; creator/owner/executor/reviewer distinct. Agent profile separates identity from model/harness/environment, with human steward and scoped project access. Deactivate rather than delete history. Temporary child processes nest under attempts unless deliberately saved as a teammate.

**Acceptance:** changing a model preserves identity/history. Deactivating an actor prevents new claims and surfaces reassignment work. Clients cannot impersonate another creator by submitting an ID. Local setup works without OAuth.

### F12 — Connections and capability discovery · P3–P5

**UI:** Settings → Connections; cards for supported harnesses/trackers, account/environment, health, last verification, reconnect and remove. Show exact capabilities rather than a generic connected badge.

**Behavior:** discovered executables are suggestions; verify authentication and availability. Observe/launch/resume/cancel/usage/permission enforcement/budget enforcement are independent capability flags. Store credentials through Keychain; redact diagnostics. Pin adapter protocol versions and provide upgrade guidance.

**Acceptance:** a connection can be observable without launch support. Missing binaries, revoked credentials and unavailable environments produce actionable states. Removing a connection preserves attempts and imported work. No fabricated launch/stop controls.

### F13 — Sessions, attempts, handoffs and evidence · P3

**UI:** issue attempt timeline with harness/model/environment, running/waiting/interrupted state, brief version, notes, artifacts and evidence. Open in harness where a valid link exists. Handoff sheet captures done/next/failed approaches/checks/questions.

**Behavior:** attach current supported Claude/Codex sessions through existing tk mechanisms; other adapters publish exact coverage. One attempt can own several session segments/child executions with explicit relationships. Persist external IDs and attribution boundaries. Resume carries context without promising provider conversation portability.

**Acceptance:** interrupted work can be resumed by another agent without losing history. Stopped process does not automatically reset issue status. Successful process cannot self-accept through a generic finish command. Usage arriving late after completion is attached once.

### F14 — CLI, MCP and machine-safe work · P1–P3

**UI:** human-readable connection/setup guidance and copyable instructions; agent APIs are not exposed as jargon in normal issue flows.

**Behavior:** schema discovery, issue create/read/search/link, readiness, atomic claim, heartbeat/release, progress, question, handoff, evidence and propose-completion operations. Stable IDs, pagination, structured errors, idempotency, revision preconditions and leases with fencing. Actor identity comes from credentials/context, not body text. Keep CLI human output and JSON output stable/documented.

**Acceptance:** racing claims have one winner, retried operations do not duplicate records, a stale lease holder cannot mutate a newer attempt, and a restart recovers pending state. A real agent can search existing work, read a match or create a ticket with provenance, claim it, update allowed fields/statuses and submit evidence while the desktop receives committed changes. Search is not a claim and a generic edit cannot bypass acceptance policy. Product 1 Linear/Jira/GitHub/Paperclip adapters retain their documented behavior and capability limits.

### F15 — Reviews, questions and human input · P3–P4

**UI:** Reviews inbox sorted by age/priority, evidence sheet with acceptance criteria, check results and diff/PR links; Accept or Request changes. Waiting-for-input cards show the question and responsible person.

**Behavior:** versioned review submission/decision, evidence tied to revision/commit, reviewer permissions, rework attempt on return. Distinguish a product decision/question from permission to use an external tool. A Tiimi button cannot approve a harness permission prompt unless an adapter explicitly supports the exact request and scope.

**Acceptance:** altered evidence or material scope changes invalidate stale approval. Accepted work can reopen with a reason. Review age is not human effort. Default acceptance is human; later automatic acceptance is a separate scoped policy with evidence rules.

### F16 — Token estimates, recorded usage and cost · P3–P4

**UI:** small board chip and detailed Usage sheet: forecast range/confidence/assumptions, recorded categories, cost source, missing coverage, attempt breakdown and original-vs-revised forecast. Human-assisted work can show usage too.

**Behavior:** retain raw provider input/output/cache events, canonical source identity, issue/attempt allocations and pricing revision. Separate forecast from retrospective rate-card cost and actual billed amounts. Include failed/review-returned attempts and child runs without duplication. Unknown model prices stay unpriced. Corrected attribution is an auditable adjustment.

**Acceptance:** importing the same provider activity through tk and T3 cannot double count it. Inclusive parent usage is not summed with children twice. Reasoning already in output is not added again. Shared sessions with ambiguous attribution retain an unassigned bucket. Forecast edits preserve the planning baseline and never convert points to tokens.

### F17 — Budgets, run policies and managed dispatch · alerts P4; execution P5

**UI:** per-issue/project/agent policy sheet with amount/metric/window, warning thresholds and supported action. Show observer-only limitations. Ready queue shows why each item is eligible or blocked. Run in T3 is an explicit issue action once verified.

**Behavior:** reserve claim before dispatch, idempotent launch or response reconciliation, external run binding, cancellation request/acknowledgment, concurrency/repository contention and restart recovery. Initial budgets warn. Supported managed adapters can gate new work and request boundary cancellation; reserve estimated exposure for concurrent runs before promising aggregate enforcement. Keep provider/harness approvals authoritative.

**Acceptance:** dropped launch responses do not create duplicate runs, canceled requests do not report stopped before acknowledgment, and stale workers cannot restart canceled work. Unknown cost policy is explicit. Limits disclose latency/overshoot behavior. Tiimi and T3 never both independently reschedule the same attempt.

### F18 — Analytics and history · P4

**UI:** notebook analytics page with simple filterable charts and accessible data tables. Filters match issue/project/sprint views. Different panels for delivery, human commitment, agent execution, review, usage and forecasts.

**Behavior:** accepted throughput, cycle-time distribution, original/final human points, scope churn, review delay/queue age, failures/retries/reopens, usage/cost by source, cost per accepted issue and forecast error with missing-coverage flags. Drill into underlying records. Export CSV with metric definitions and timeframe.

**Acceptance:** all counts reconcile to source events; canceled/duplicate/reopened issues have documented treatment. Reports distinguish cost incurred in a window from lifetime cost of its issues. No model leaderboard or claimed causal productivity gain from incomparable tasks. Empty history shows an empty state, not demo charts.

### F19 — Appearance extensions and marketplace · P1 foundation; P3 import; P5 public catalog

**UI:** Appearance sheet plus Discover/Installed/Updates theme browser, detail/preview and clear install/apply/revert controls. Preserve the default Notebook. Sticker packs decorate supported slots rather than enlarging issue cards.

**Behavior:** versioned declarative theme API, package authoring/validation, local import/export, offline assets, compatible updates, rollback, default-theme recovery, public catalog search, publisher attribution and reporting. Curated publishing first, self-service portal P7. No executable extension scripts or direct VS Code package compatibility promise.

**Acceptance:** a community author packages a theme and a user finds/installs/updates/removes it through the app. Catalog failure never blocks local work. All components, editors and charts honor tokens. Malformed packages cannot write arbitrary files, execute code or access issue data. See the full [marketplace specification](tiimi-theme-marketplace.md).

### F20 — Import/export, backup and recovery · P1–P5

**UI:** Data settings with import preview, field/status/identity mapping, backup status, export selection and restore flow. Destructive restore is explicit; preview counts and warnings before applying.

**Behavior:** migrate current tk JSON with immutable source backup; export portable JSON plus Markdown/CSV and attachments; local automatic backup with retention; SQLite-consistent snapshots. External tracker imports are resumable and idempotent with source IDs. Start with tk/JSON and GitHub/Linear mappings; preserve existing Product 1 Jira support, with deeper Product 2 Jira import mappings in P7 without claiming lossless parity. Imported items and linked external-tracker work are explicitly different modes: each item has one declared authoritative tracker, and bidirectional synchronization is enabled only after field ownership and loop prevention are defined.

**Acceptance:** migration interruption leaves either valid old or valid new data; repeated imports do not duplicate; unknown fields preserved/unmapped. Restore verifies integrity and works on a clean install. Data export excludes credentials. Moving personal work to a shared workspace requires a visible copy/move preview and actor/ID mapping; it is never automatic.

### F21 — Native Mac behavior and updates · P0–P5

**UI:** normal Mac close/hide/quit behavior, optional menu-bar status, quick capture, native dialogs, open-in-editor/harness, notifications and update sheet consistent with notebook style. Separate Close window from Stop collection.

**Behavior:** optional background/login service, one service instance, Keychain, sleep/wake recovery, permission errors, signed/notarized distribution, stable/preview update channels, CLI install path and clean uninstall. Support Apple silicon first; Intel availability depends on the P0 build/test result and is stated explicitly at launch. Set minimum macOS after shell/dependency validation.

**Acceptance:** app/helper updates are coordinated and version-compatible; active work and drafts survive restart. Unsigned/tampered updates fail closed. App launch from Finder works without shell PATH assumptions. Quit/uninstall never silently deletes user data or leaves uncontrolled helper copies. No auto-update restarts active work without the configured user choice.

### F22 — Waitlist and invite-only launch · P4–P5

**UI:** public landing/download page uses the same brand; local download is distinct from Join teams waitlist. Capture minimal contact and use-case information, show submission state and explain invitation access.

**Behavior:** consent-aware waitlist storage, duplicate handling, basic abuse controls, operator invitation queue, download/release notes/docs links and support path. Marketplace browsing does not require joining teams. Collect no local task data through waitlist signup.

**Acceptance:** signup persists and duplicates behave correctly; no automatic marketing/outreach implied by implementation. Local app remains usable without enrollment. Build the page/service before separately authorized publication or email campaigns.

### F23 — Hosted identity, invitations and access · P6

**UI:** system-browser sign-in, explicit desktop connection, shared workspace switcher, Teammates/People invite/manage, pending/expired invitation states, role/project access and device/session management.

**Behavior:** Supabase Auth with PKCE and tested desktop exchange, scoped agent credentials, owner/admin/member/viewer defaults, membership invitation/accept/revoke/remove, primary-owner transfer, project access, deactivation and audit. A user signing in does not automatically receive team access. Separate authentication from domain authorization.

**Acceptance:** cross-workspace access fails through UI/API/agent tools; revoked invitations cannot be reused; access removal prevents new server actions and invalidates local replicas on reconnect. Do not promise revocation can erase already exported or offline-copied data. Service credentials never enter desktop/browser bundles.

### F24 — Hosted web client, sync and team activity · P6

**UI:** shared web app reuses notebook components and core routes; desktop shows synced/pending/conflict/offline status. Conflict sheet preserves both versions. Inbox includes assignment, mentions, input requests and reviews with read/unread controls; notifications are configurable.

**Behavior:** authenticated Go command API, authoritative PostgreSQL claims, transactional event/change feed, local outbox, snapshots/cursors, tombstones, permission changes and retries. Offline drafts/ordinary edits can queue; claims/dispatch/acceptance/membership changes require confirmed authority. The web client initially prioritizes online correctness; browser offline parity is a later expansion.

**Acceptance:** two devices cannot both obtain one exclusive claim. Reconnect catches missed events without duplicate writes or skipped committed changes. Conflicts are visible and recoverable. Notes/reviews/attachments sync only within explicit access. Notification delivery can retry without duplicate inbox entries. Realtime transport outages do not lose durable changes.

### F25 — Operations, open-source release and ecosystem · P5–P7

**UI:** About/version/support, redacted diagnostic export, data ownership controls, changelog and help. Contributor/theme author docs are accessible from appropriate settings.

**Behavior:** reproducible documented builds, third-party notices, retain existing MIT direction for the local code, release checksums/signatures, vulnerability reporting, adapter/theme compatibility policy, migration support and opt-in diagnostics. Hosted service adds retention, database plus asset backups, restore drills, monitoring, limits and billing/entitlements once a paid pilot is defined.

**Acceptance:** another developer can build the local app from a clean documented environment. No paid service/key is needed for local tracker use. Hosted billing failures do not remove local data. Theme publishing, updater signing and workspace administration have separate credentials and permissions. Do not claim a price or final hosted billing model until validated.

## 5. Domain and persistence design

### Objects and essential relationships

| Object group | Essential contents |
|---|---|
| Workspace / team / membership | IDs, local/shared mode, settings, role/access, lifecycle |
| Actor / agent profile | Human/agent/system kind, display identity, steward, capabilities, deactivation |
| Connection / execution profile | Provider/harness/environment, secret reference, verified capabilities, versioned defaults |
| Project / milestone | Goal, owner, target, repository references, archive state |
| Issue | UUID/display ID, type, parent/project, title/document, category/status, priority/rank, creator/owner/executor/reviewer, revision |
| Dependencies / labels | Typed graph and stable label IDs; cycle validation |
| Field definitions / values | Types/options/scope/rules/schema revision and historical interpretation |
| Sprint / membership / snapshots | Goal/dates, original commitment, scope events and close report |
| Attempt / session / claim | Frozen brief/profile, external identifiers, lifecycle, lease/fencing generation |
| Evidence / handoff / review | Source revision/commit, checks/artifacts, submission and acceptance decisions |
| Usage / allocation / forecast | Canonical usage identity, raw tokens, coverage, pricing, allocation, estimate revisions |
| Budget policy / reservation | Scope/metric/window, enforcement capability and active exposure |
| Comment / document / attachment | Attributed content, version/schema, local/remote asset references |
| History / operation receipt / feed | Actor, operation ID, entity revision, timestamp and ordered cursor |
| Theme install / preferences | Package/version/digest, active/previous theme, personal accessibility overrides |

Do not generate every table in one migration before a feature uses it. Establish stable IDs/revisions early; add bounded migrations per milestone. No credentials in ordinary entities/exports. Times are recorded in UTC; workspace timezone controls display and sprint calendar boundaries. Amounts use exact representations with currency and price provenance.

### Commands and events

Commands carry authenticated actor context, workspace ID, request/operation ID, expected entity revision where needed, and typed input. Replies contain the committed result/revision or a structured error such as `validation_failed`, `revision_conflict`, `claim_held`, `permission_denied`, `capability_unavailable` or `schema_incompatible`.

Store operation receipts with the domain transaction, including an input hash so reuse of an ID with different input fails. Outbox/event delivery is at least once; consumers deduplicate. Define retention windows and late-retry behavior. Do not promise exactly-once external process execution without an adapter-supported idempotency/reconciliation mechanism.

Freeze the brief and effective execution profile per attempt. Material scope changes require acknowledgment/new attempt. A claim includes a generation/fencing token, expiry and heartbeat; an old worker cannot mutate a newer claim. Review acceptance references evidence and the submitted revision.

### Migration and rollback

Inventory current JSON/config/session/cost stores and imported external identifiers. Stop or coordinate old writers, take a consistent immutable backup, import into a new SQLite file, validate counts/references/tokens, then atomically switch the store marker. Preserve original IDs and derive only explicitly missing fields. Legacy unknown creator/owner values should remain unknown or marked migrated, not invented.

Prevent an older CLI from continuing to write stale JSON after migration. Use a compatibility marker and actionable upgrade path; retain read/export recovery. A schema rollback is not necessarily an automatic down migration. Restore a validated backup into a separate location and replay/export later changes where possible; never silently drop newly written work to make an older binary launch.

## 6. Hosted authority and privacy boundaries

Personal workspaces remain local unless explicitly moved/shared. Team sign-in cannot upload all local repositories, transcripts or issues. Sync only chosen workspace data; default usage ingestion reads local logs and forwards normalized events rather than raw transcripts. Sharing evidence/source files is an explicit product action.

Shared work has central claims and versioned edits. A local optimistic row is marked pending until confirmed. Concurrent field edits may merge only when independent field revisions permit; description conflicts retain both versions. Comments and usage are append/idempotent operations. Board ordering uses a server-approved rank/rebalance policy. Deletion uses tombstones and retention; access removal invalidates affected records on the next trusted sync.

Cursor ordering must follow committed changes, not the numerical order of an independently allocated PostgreSQL sequence. Initial implementation serializes each workspace feed counter in the same transaction as mutations and documents snapshot/replay guarantees. Test stalled earlier transactions, retries, pagination, permission changes, retention expiry and resnapshot recovery.

Supabase Realtime can notify clients to fetch a durable feed; it does not replace that feed. Keep server jobs in durable DB queues initially. One trusted API path owns readiness, claims, evidence acceptance and budget policies; direct generic CRUD must not bypass it. See the backend/sync comparison and source evidence in [stack research](tiimi-stack-research.md).

## 7. Quality, observability and launch acceptance

### Tests that matter

- Domain invariants: estimate/readiness parity, dependency cycles, actor scope, review revision, claim fencing and request idempotency.
- Storage integration: concurrent claims, transaction rollback, migration interruption, duplicate usage, backup restoration and schema compatibility.
- Adapter contracts: actual supported observations, reconnect/late events, provider usage semantics, unknown capabilities and cancellation acknowledgment.
- UI workflows: keyboard create/edit/move/review; autosave recovery; custom fields; sprint carryover; theme preview/revert; conflict recovery.
- Native Mac acceptance: Finder launch, Keychain, sleep/wake, second launch, close/quit/background behavior, deep links and signed update/uninstall.
- Hosted isolation and sync: two-user/two-device races, access revocation, offline queue replay and server-side policy enforcement.
- Theme lifecycle: schema/asset validation, malicious archives, signed catalog, offline use, downgrade/rollback and all required component states.

Use Go tests/race testing for relevant concurrency, Vitest/Testing Library for meaningful UI logic and Playwright for the shared browser surface. Prove a native automation approach in P0 and retain manual packaged-app checks until reliable; do not label browser tests as desktop end-to-end coverage. Each feature owns its acceptance scenarios rather than a large final testing phase rescuing incomplete work.

### Performance budgets to measure, not marketing claims

P0 sets hardware and datasets. Initial targets: usable local cold launch around 2 seconds on the agreed reference Mac, ordinary local command feedback within 150 ms at p95 excluding expensive imports, interactive search within 200 ms at p95 on a 10,000-issue fixture, and smooth scrolling without material main-thread stalls. These are provisional engineering budgets, not measured results or guaranteed device requirements. Measure before finalizing thresholds; keep raw results with build/hardware metadata.

Incrementally ingest usage rather than rescan whole transcripts every poll. Cap rendered rows, event payloads and memory caches. Background CPU, idle wakeups and battery impact are explicit measurements. Do not optimize a static mockup and assume the data-backed app performs identically.

### Accessibility and resilience

Keyboard parity, visible focus, VoiceOver labels/status announcements, text scaling, reduced motion/decorations, contrast and non-color-only signals are release requirements. Keep the notebook fonts for their appropriate roles. Test large issue counts, long titles, non-Latin text, IME entry, emoji, mixed currencies, absent data and unavailable networks.

Log structured redacted errors with correlation/operation IDs, adapter versions and coverage state. User-triggered diagnostic export previews included data. Crash/usage telemetry is opt-in and excludes raw issue bodies/prompts by default. Hosted monitoring covers error rate, claim conflicts, queue lag, sync lag, backup age and storage; each alert has an operator action.

### Definition of done

A feature is complete when the production UI and required CLI/API path work against durable data, failure/restart cases pass, accessibility and visual checks pass, relevant tests pass, migration/export behavior is defined, and docs reflect actual capability. No fake telemetry, placeholder action or sample-data screen can be counted as shipped functionality.

## 8. Delivery phases and gates

These are dependency-driven milestones. Durations are initial planning estimates for **two experienced engineers working full time**, with existing Go code reused and design fixed. They are not externally validated forecasts; re-estimate after P0/P1. Agent assistance is not assumed to eliminate integration/review work. A solo implementation needs its own capacity plan.

| Phase | Scope / exit artifact | Dependencies | Provisional duration |
|---|---|---|---|
| **P0 — Verify architecture** | Wails packaging/lifecycle spike, native test approach, design fixtures, protocol ADR and scaffold | Existing code/design | 3–5 working days |
| **P1 — Durable core** | Extract Go service, SQLite migration, actors/issues/revisions, CLI parity, backups and claims | P0 | 2–3 weeks |
| **P2 — Usable notebook** | Shell, issue board/list/detail, search/capture, project basics, workflow UI | P1; component work can begin during P1 | 2–3 weeks |
| **P3 — Human–agent private alpha** | Teammates, real attached sessions, machine contracts, handoffs/reviews, custom fields, usage, local themes | P2 | 2–4 weeks |
| **P4 — Planning and insight** | Sprints/snapshots, analytics, forecasts/budget alerts, project depth, waitlist implementation | P3 | 2–3 weeks |
| **P5 — Public Mac + marketplace** | Curated catalog lifecycle, author tooling, signed updates/recovery, adapters/import polish, launch docs | P4; marketplace backend can develop earlier | 2–3 weeks |
| **P6 — Invite-only teams** | Hosted authority, auth/invites, web client, sync/conflicts, team notifications, recovery | Stable local contract; may start after P3 with separate capacity | 4–6 weeks |
| **P7 — Ecosystem depth** | Publisher portal, deeper harness dispatch, calibrated forecasts, optional extended types/integrations | Relevant P5/P6 foundations | 2–4 weeks per agreed bounded scope |

If phases run mostly sequentially, this suggests roughly 11–17 implementation weeks to the specified public Mac scope for that team. Reserve another 20–30% for integration/release uncertainty, giving an initial planning envelope of about 13–22 calendar weeks before external scheduling delays; teams adds its own engineering and pilot time. These ranges need recalibration from actual P0/P1 throughput. Marketplace, native distribution and synchronization must not be compressed out of the estimate because the board UI looks finished.

### P0 gate

Pass a real persisted command from the approved UI, helper/service restart, typed event, native text/input/accessibility check and packaged signed update path. Establish stable toolchain versions and minimum OS/architecture targets. If signing credentials/hardware are unavailable, complete the unsigned technical spike and record distribution verification as outstanding; do not declare the release gate passed. Tauri fallback has a concrete failed-capability reason.

### P1 gate

Migration and restore round trips preserve issues/comments/sessions/raw usage; CLI and desktop clients share truth. Racing claims and stale-writer tests pass. Current Product 1 adapter tests remain green. No old daemon can continue corrupting or diverging from migrated state.

### P3 private-alpha gate

Run a real human task with required points and an agent task with validated brief, interruption/handoff, agent-created follow-up, usage capture, review rejection and acceptance. Everything survives relaunch. Local theme authoring/import works. Use this internally before expanding hosted scope.

### P5 public-release gate

All local public features F01–F22 applicable to this release work with real data; theme discovery/install/update is live and maintained; a clean Mac installation and upgrade/restore are exercised. Publish the exact adapter/OS support matrix. Waitlist and release materials are ready; external publication remains an explicit release action, not a side effect of writing this plan.

### P6 team-pilot gate

Two people and at least two agent identities work across two devices: invite/access, simultaneous edits, one-winner claim, offline ordinary edit, revoke access, review and cost report all behave correctly. Restore database plus assets. Run a small invited cohort before wider team availability; record what they stop using and where coordination still breaks.

## 9. First implementation sequence

The [backlog](tiimi-implementation-backlog.md) supplies ticket-sized work. Start with these changes in order:

1. Put the frozen design/specs under the existing repository's version control; record invariants and source links.
2. Create the Wails/React notebook shell with production token components and a transport-neutral client interface; retain a separate fixture mode.
3. Extract the minimal Go domain/service for create/read/update issues with actor attribution and revision preconditions.
4. Add SQLite migrations and a migration/backup tool; use a fixture workspace until restore has been verified.
5. Connect desktop and CLI through the single service; prove one edit is visible from both after restart.
6. Verify native packaging, update trust, helper ownership and compatibility; settle the shell gate before adding feature pages.
7. Expand the first workflow to readiness, human points, agent context, attempts, evidence and acceptance.

These first changes are intentionally small enough to review. Do not build eight static pages before proving persistence and agent semantics. Use fixtures for visual testing, clearly separated from real workspaces.

## 10. Risks, defaults and scope control

| Risk | Concrete response |
|---|---|
| Wails v3 regression or native edge case | P0 verification and Tauri fallback; no early dependence on experimental backend |
| Go extraction disrupts tk | Small package moves, compatibility facade, existing test suites and release-path checks |
| Two local services or old writers | Singleton/protocol handshake, migration marker, explicit collector ownership |
| Misleading token/cost precision | Unknown/partial states, versioned forecasts, canonical source dedupe and audited allocation |
| Harness integration appears broader than it is | Capability matrix, installed-version probe, real contract tests |
| Theme packages affect trust or readability | Declarative schema, bounded assets, signature validation, recovery and invariant checks |
| Team sync grows into a research project | Bound offline mutations, authoritative commands, compare sync engines before widening scope |
| Too much release scope | Preserve complete roadmap; cut by documented release boundary, never ship fake controls |
| Product overlaps strong alternatives | Test cross-harness continuity and review benefit with real users; measure repeated use |
| Marketplace/community support load | Curated catalog first, documented publisher/reporting processes and compatibility policy |

Defaults chosen so work can start: Wails stable, Go-owned domain, SQLite local, React headless UI, declarative themes, curated public catalog, optional sprints, human acceptance, and Supabase-backed invite-only teams. The unresolved items are measurable implementation gates: shell/package behavior, exact adapter capabilities, minimum OS, performance budgets and forecast calibration. None requires redesigning the approved notebook.
