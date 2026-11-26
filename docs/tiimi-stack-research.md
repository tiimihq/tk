# Tiimi technology stack: research and architecture decision

Research date: 17 November 2026. Status: recommended implementation baseline, subject to the explicit P0 verification gates in the [build plan](tiimi-build-plan.md). This document compares current official documentation and selected source with Tiimi's actual code. No framework benchmark, production deployment, or packaged-app experiment was performed during this research.

## 1. Recommended stack

**Wails v3 stable + Go + React/TypeScript/Vite + SQLite** for the local Mac product. **The same Go domain service + PostgreSQL/Supabase Auth and Storage** for hosted teams. Share React components and client contracts with the future web application. Build the appearance marketplace as a small independent registry of declarative packages.

Wails is the recommendation because the existing asset is a Go product, not only an HTML mockup. It avoids adding a Rust application layer while retaining a web UI that can reproduce the approved notebook and later serve teams. Tauri remains the desktop fallback if Wails fails the distribution, accessibility, or lifecycle gate. This is a fit judgment, not a universal framework ranking.

| Layer | Choice | Reason / boundary |
|---|---|---|
| Desktop shell | Wails v3 stable; v3.1.0 is the verified research baseline | Go services and native WebKit UI; use standard supported backend first |
| Domain / integrations | Existing Go module, extracted into packages | Reuse tk/tkd, tracker adapters, usage readers, credentials and tests |
| Desktop data authority | One local Go service, SQLite | Desktop, CLI, agent tools and collector share commands and transactions |
| SQL access | `database/sql`, `modernc.org/sqlite`, sqlc queries, versioned SQL migrations | Explicit transactions, generated queries; no renderer SQL access |
| Frontend | React, strict TypeScript, Vite, pnpm | Static desktop bundle; reusable UI for web; no Node server in installed app |
| Components / styling | React Aria primitives, CSS Modules, semantic CSS variables | Accessible behavior with Tiimi's own appearance; themes become a stable contract |
| Data presentation | TanStack Query; Table/Virtual where warranted | Cache service results, virtualize large views; never a second source of truth |
| Routing | React Router declarative mode | Desktop memory routing and web URL routing behind the same route model |
| Editor | Tiptap open-source core, bounded document schema | Rich descriptions and comments without coupling to a paid editor service |
| Drag and drop | dnd-kit adapter after P0/P2 spike | Pointer and keyboard operations, non-drag fallback; pin one supported package generation |
| Charts | Small SVG/React chart components first | Few defined metrics, full theme control, accessible table equivalents; add a chart dependency if interactions justify it |
| Team API | Go HTTP service with generated OpenAPI client | Shared domain policies; one command implementation across clients |
| Team storage / login | Supabase PostgreSQL, Auth, Storage | Existing FocusBae familiarity; relational data and managed auth |
| Team synchronization | Bounded command outbox + server change feed initially | Explicit conflict semantics and central claims; evaluate a sync engine before broad offline collaboration |
| Marketplace | Signed static catalog + immutable package files initially | Public browsing without an account; curated publishing can start with reviewed submissions |
| Web / publisher portal | Shared React app; Next.js only for public/SSR portal needs | Keep SSR/auth-server concerns outside desktop code |
| Distribution | macOS signing/notarization, signed updater, GitHub CI/releases | Local install and update work independently of a Tiimi account |

Pin exact dependencies and toolchains in the P0 scaffold. Do not install `latest` during releases. Existing tk declares Go 1.26.0; Wails v3.1.0 also declares Go 1.26.0 with a 1.26.10 toolchain. Verify a supported patched toolchain and module compatibility before locking the release. [Wails go.mod](https://github.com/wailsapp/wails/blob/v3.1.0/v3/go.mod).

## 2. Desktop shell comparison

| Candidate | Fit for existing Go | Approved UI and future web | Native/distribution implications | Principal cost | Decision |
|---|---|---|---|---|---|
| **Wails v3** | Direct Go bindings; shared packages | React/CSS UI reusable | Native windows, tray, updater and packaging documented | Recently stabilized major release; verify real app lifecycle and automation | Preferred, gated by P0 |
| **Tauri v2 + Go sidecar** | Reuse through process/IPC boundary | Same React/CSS reuse | Capability-scoped shell, external binary packaging, signed updater | Go + Rust + TypeScript and sidecar lifecycle/build ownership | Strong fallback |
| **Electron + Go service** | Go stays behind IPC | Same React/CSS reuse; bundled Chromium | Broad desktop APIs and consistent renderer version | Ships Chromium/Node; additional update/runtime surface | Choose if WebKit behavior or tooling blocks the other shells |
| **SwiftUI/AppKit + Go service** | Requires service/FFI boundary | Native implementation would duplicate most web UI | Highest direct access to Mac conventions | Separate UI for teams web and custom theme rendering | Choose only if native platform behavior becomes the dominant requirement |
| **Wails v2** | Direct Go reuse | Same frontend approach | Established older generation | New product would start behind current v3 APIs | Do not start here without a specific v3 regression |

The recommended shell does not determine the artwork. Every web shell can render the accepted notebook; no framework justifies replacing it with its default component theme.

### Current evidence that changes older comparisons

Wails v3 is no longer only the beta discussed in older articles. The official [v3.1.0 release](https://github.com/wailsapp/wails/releases/tag/v3.1.0), published November 1, is not marked prerelease. Current [migration documentation](https://v3.wails.io/migration/v2-to-v3/) identifies v3 as stable. Its [FAQ](https://v3.wails.io/faq/) covers multi-window, tray, dialogs and a built-in updater. The release also introduces experimental backend/build options; those are not required for Tiimi's first release.

The [binding documentation](https://v3.wails.io/features/bindings/methods/) generates TypeScript from Go services. Only register a small application facade: a public Go method exposed by the shell is an API, not an internal helper. Keep credentials, arbitrary file reads and subprocess execution outside that facade.

Inspected Wails updater [verification source](https://github.com/wailsapp/wails/blob/v3.1.0/v3/pkg/updater/verify.go) and [configuration](https://github.com/wailsapp/wails/blob/v3.1.0/v3/pkg/updater/config.go). Pinning a public key makes signatures mandatory; missing signatures then fail closed. Tiimi must set that key and test tampered/missing signatures. Checksum validation alone is not the authenticity policy. Native code signing and notarization are still separate distribution steps. [Wails update tutorial](https://v3.wails.io/tutorials/04-self-update-a-wails-app/).

Tauri documents [external binaries](https://v2.tauri.app/develop/sidecar/) and its [updater](https://v2.tauri.app/plugin/updater/). A Go process is supported by that model, but Tiimi must still implement version negotiation, startup, recovery and shutdown. Its [architecture](https://v2.tauri.app/concept/architecture/) is a useful fallback without rewriting the domain or UI.

Do not repeat the outdated blanket claim that Tauri cannot automate macOS: current [WebDriver documentation](https://v2.tauri.app/develop/tests/webdriver/) describes WebdriverIO's embedded driver on macOS. Direct upstream `tauri-driver` still differs. If the fallback is selected, test the documented embedded route and exclude testing plugins from production builds.

Electron's [process model](https://www.electronjs.org/docs/latest/tutorial/process-model) isolates renderer work from the main process; [sandbox guidance](https://www.electronjs.org/docs/latest/tutorial/sandbox) makes clear that enabling renderer Node integration changes that boundary. Its bundled engine is valuable for consistency, with a larger packaged runtime by architecture. No MB, RAM or startup-time advantage is asserted without measuring Tiimi builds.

Apple documents [SwiftUI/AppKit application structure](https://developer.apple.com/macos/get-started/) and [WebKit embedding](https://developer.apple.com/documentation/webkit). A Swift shell around web content is possible, but would make us maintain our own bridge and distribution integration. It offers less immediate reuse than Wails for this repository.

### P0 comparison experiment and decision rule

Implement only a thin Wails prototype first: accepted notebook screen, typed service call, change event, second launch, quick-capture window, Keychain lookup, real persisted issue, close/reopen, and signed update between two test builds. Use the actual Mac workflow and the planned helper process. Do not port every feature to two shells.

Measure cold/warm launch, idle memory/CPU, foreground list interactions, helper recovery, VoiceOver, keyboard traversal, text input/IME and editor behavior. Verify 10,000-issue fixture navigation and 100,000 usage events without rendering every record. Report hardware, macOS, build mode and dataset alongside measurements. These counts are proposed test fixtures, not known capacity limits.

If a blocking Wails defect cannot be resolved within the P0 investigation budget, repeat the failed capability in a thin Tauri prototype and adopt it if it passes. Do not treat a screenshot or successful `dev` launch as proof of shipping readiness. Native macOS automation is a P0 deliverable; frontend browser tests alone do not validate signed-app behavior. Retain a documented manual native acceptance pass until automation is trustworthy.

## 3. Reusing tk without creating two products internally

The current repository at `tk/` is clean at inspection and is the Git root; the surrounding workspace directory is not a Git repository. Most Go behavior remains in `package main`. `backend.go` already centralizes tracker adapters, `daemon.go` collects usage, `service.go` manages optional login startup, `secrets.go` uses the OS secret store, and `internal/board` is a terminal UI adapter. Local persistence is locked JSON, not the proposed SQLite domain.

Extract reusable packages in that Git repository. Keep the CLI install/build path working while extracting; change release entry points deliberately if `main` later moves to `cmd/tk`. Add the desktop command as `cmd/tiimi`. The proposed structure is:

```text
tk/                              # existing repository, preserve history
  main.go                        # compatible CLI entry during migration
  cmd/tiimi/                     # Wails shell and thin bound facade
  internal/domain/               # issues, actors, policies, attempts, reviews
  internal/app/                  # transactional command/query services
  internal/storage/sqlite/        # local migrations and generated queries
  internal/storage/postgres/      # added for hosted teams
  internal/service/              # local daemon API, subscriptions, lifecycle
  internal/client/               # CLI/desktop local service client
  internal/adapters/             # trackers, harnesses, usage providers
  internal/themes/               # package validation, install, registry
  internal/sync/                 # later shared-workspace reconciliation
  apps/desktop/                  # frontend entry and shell configuration
  apps/web/                      # later shared workspace client
  apps/portal/                   # public catalog, waitlist, publisher UI
  packages/ui/                   # notebook components and tokens
  packages/client/               # transport-neutral TypeScript interface
  packages/theme-schema/         # JSON Schema and authoring fixtures
  api/                           # OpenAPI / JSON Schema contracts
  docs/                          # version-controlled plan and ADRs
```

Move/copy the planning docs into repository docs as an explicit setup task; do not initialize an accidental outer Git repository or move the existing history. No repository restructuring was performed for this plan.

One `tkd serve` service owns each local store. The desktop's Go facade and CLI use the same local client over a per-user Unix socket. The service can start on demand; login persistence is optional. The desktop does not open a competing write connection. Use owner-only socket directory permissions, instance locking, bounded requests, protocol negotiation and recovery of stale socket files. The current `tk daemon` does not yet implement this API; this is new work.

Generated Wails bindings implement the desktop transport; the future web client implements the same `TiimiClient` interface over HTTP. Keep business validation in Go. UI validation helps users but cannot authorize a command. Commit result, audit event, revision and change-feed record together; notify clients after commit. On missed notifications, reread by cursor.

## 4. Data storage comparison

| Option | Strength | Mismatch / cost | Decision |
|---|---|---|---|
| Locked JSON | Current simple implementation; easy inspection | Relations, concurrency, history queries and migrations become awkward | Import source and compatibility layer |
| SQLite | Transactions, portable local file, relational queries and full-text index | One writer at a time; requires correct backup/migration/lifecycle | Local authority |
| IndexedDB / browser SQLite | Good for browser-owned offline data | CLI and daemon would depend on renderer lifecycle or a second database | Future web cache only if needed |
| Embedded/local PostgreSQL | Same engine as server | More installation, process and update burden for a desktop app | Avoid |
| Cloud-only PostgreSQL | Clear shared authority | Fails no-account/offline Mac promise | Hosted team authority only |

Use WAL and short write transactions, foreign keys, bounded busy retries and a controlled writer. SQLite documents concurrent readers with only one writer in [WAL mode](https://sqlite.org/wal.html). Use its [online backup API or VACUUM INTO](https://sqlite.org/backup.html), rather than copying a live `.db` and forgetting WAL state. [FTS5](https://sqlite.org/fts5.html) is sufficient for initial local search; semantic/vector search is not a prerequisite.

18 November clarification: search is a shared Go query service consumed by the UI, CLI and MCP, not a UI-only filter. Agents use their existing language model to choose typed search/mutation operations; ordinary queries need no extra inference. In-app natural-language input can compile into the same validated filter structure, and meaning-based retrieval can be added without replacing SQLite. See [search and agent contracts](tiimi-search-and-agent-contracts.md) for capability boundaries and delivery requirements.

`modernc.org/sqlite` supplies a CGo-free database/sql driver and supports macOS architectures. Its dependency and toolchain requirements still need pinning. [Driver documentation](https://pkg.go.dev/modernc.org/sqlite). `mattn/go-sqlite3` is the alternative if measured compatibility/performance justifies CGo in the CLI. Avoid adopting a new SQLite driver because of vendor benchmark numbers alone.

sqlc explicitly supports [SQLite-to-Go generation](https://docs.sqlc.dev/en/latest/tutorials/getting-started-sqlite.html). Use separate SQLite and PostgreSQL query sets with a shared domain contract and conformance scenarios. SQL dialects, concurrency and migrations do not become identical because both are relational. Avoid a large ORM initially; important claim, history and usage queries should remain inspectable.

Use normal current-state tables plus append-only history/outbox records. Full event sourcing is unnecessary for v1. Store document schema versions, entity revisions, stable UUIDs and separate display numbers. Keep monetary amounts in exact decimal/fixed-scale representations with currency and provenance; serialize integers beyond JavaScript's safe range as strings. Never use UI floating point sums as the cost ledger.

## 5. Frontend decisions and alternatives

React reuses the team's FocusBae experience and offers a broad set of headless components. Svelte is a credible lighter-authoring alternative; Vue is also capable. Neither provides a product-specific benefit strong enough to justify changing the team's working stack. Framework performance must be measured on our virtualized issue views, not inferred from generic demos.

[React Aria](https://react-aria.adobe.com/styling) ships behavior without default styles. This fits the fixed notebook design better than adopting a complete visual component kit. Radix is an acceptable fallback for individual missing primitives, but avoid two competing focus/dialog systems. CSS Modules handle component layout; semantic CSS variables handle themes. Tailwind can be used for a bounded utility layer if helpful, but hard-coded utility colors must not bypass theme tokens. No framework default skin replaces the reference.

[TanStack Query](https://tanstack.com/query/latest/docs/framework/react/overview) handles asynchronous query caching, including calls to the local service. Its cache is disposable: persisted drafts/outbox live in the service, not in query persistence. Use React state for temporary UI state; add a general global state library only when a concrete shared state warrants it. [React Router modes](https://reactrouter.com/start/modes) allow routing without requiring a full-stack server framework in the desktop bundle.

Tiptap's [schema model](https://tiptap.dev/docs/editor/core-concepts/schema) and [JSON representation](https://tiptap.dev/docs/editor/core-concepts/introduction) support bounded, versioned descriptions. Choose paragraphs, headings, lists/checklists, code, links, references and attachments. Keep canonical JSON plus derived Markdown/plain text for agents/search/export, with round-trip rules and visible loss warnings. Use only reviewed open-source extensions; commercial features are not implicitly included. [Core licensing/product boundary](https://tiptap.dev/).

Publish the allowed document-node schema independently of the editor package. Go validates that bounded schema and extracts plain text; it does not need to reproduce ProseMirror's editing engine. Cross-language fixtures verify the editor, API, Markdown import/export and legacy description migration agree. Do not run a Node server just to validate a desktop description.

Drag-and-drop must preserve focus and announce moves; also provide Move to status and keyboard reorder. The [dnd-kit accessibility guide](https://dndkit.com/legacy/guides/accessibility/) is explicitly under legacy documentation now. Pin and evaluate the current supported package generation before coding; do not mix legacy tutorials and new APIs. Use virtualization only after verifying drag targets, variable card heights and keyboard access.

Bundle fonts and assets locally, including their license notices. The reference's Google Fonts network import is a mockup convenience, not production offline behavior. Enforce contrast and visible focus while retaining the palette. WCAG's [minimum contrast guidance](https://www.w3.org/WAI/WCAG22/Understanding/contrast-minimum.html) specifies 4.5:1 for normal text and 3:1 for qualifying large text; checking those ratios alone is not a complete accessibility audit.

## 6. Hosted backend and synchronization comparison

| Backend approach | Benefit | Tradeoff for Tiimi | Decision |
|---|---|---|---|
| Supabase + Go application API | PostgreSQL, Auth and Storage; existing team knowledge | Shared-work domain, authorization and offline sync still our responsibility | Preferred team baseline |
| Managed PostgreSQL + separate OIDC/auth/storage | Maximum vendor separation; Go retained | More services, configuration and operations | Escape path if Supabase constraints matter |
| Convex | Reactive TypeScript backend and integrated database/functions | Different domain/runtime from the Go local product | Good for a greenfield TS app; weaker fit here |
| Firebase/Firestore | Client caching and broad client platform support | Different storage/query model; offline edits do not establish exclusive claims | Do not choose as primary issue database |
| Self-hosted full stack from day one | Operational control | Deployment, auth, mail, backups and upgrades expand launch work | Publish deployable boundaries; mature self-hosting after hosted pilot |

Convex describes its [reactive TypeScript database model](https://docs.convex.dev/understanding/overview). Firestore has [offline persistence](https://firebase.google.com/docs/firestore/manage-data/enable-offline), but its [transaction documentation](https://firebase.google.com/docs/firestore/manage-data/transactions) says client transactions fail offline. These are capabilities/tradeoffs, not claims that either service cannot build a tracker.

Supabase Auth provides [PKCE](https://supabase.com/docs/guides/auth/sessions/pkce-flow). Open login in the system browser; validate state/redirect and exchange securely; keep refresh credentials in Keychain. Login grants membership only through an accepted invitation or an authorized workspace-creation policy. Agent credentials are scoped to an agent/service identity, not a copied person's session.

The Go API enforces domain commands and tenant access. For user-scoped database paths, apply tested RLS or an explicit transaction-local identity with a restricted DB role; never assume a privileged Go connection is protected by RLS. Supabase documents that [service-role credentials bypass RLS](https://supabase.com/docs/guides/database/postgres/row-level-security). They must stay server-side. Avoid direct client writes that bypass readiness/review/claim policies. Keep administrative operations separate and audited.

### FocusBae reuse: patterns, not an automatic transplant

Read the local [team package](../../focusbae/focusbae-team/package.json), [workspace migration](../../focusbae/focusbae-team/supabase/migrations/20261019000000_workspaces.sql), [desktop grants](../../focusbae/focusbae-team/supabase/migrations/20261020030000_desktop_grants.sql), [redemption helper](../../focusbae/focusbae-team/src/lib/desktop-connect.ts) and [token endpoint](../../focusbae/focusbae-team/src/app/api/desktop/token/route.ts). These show Next.js/Supabase, membership and invitation functions, RLS, and a short-lived browser-to-desktop grant with a challenge/verifier.

Reuse UX and tested concepts after a targeted auth review. The helper redeems the stored grant before checking the verifier in application code; Tiimi should verify the challenge and consume the grant atomically, or use supported standard PKCE end to end. This observation is not a full security assessment of FocusBae. Do not copy its domain tables, package versions or privileged-session-minting flow without evaluating Tiimi's requirements.

### Synchronization is a separate decision

| Approach | What it buys | What remains | Recommendation |
|---|---|---|---|
| Command outbox + ordered change feed | Simple authority and explicit conflicts for bounded offline work | Cursor correctness, deletion/access removal, retries and snapshot recovery | Teams invite-only baseline |
| PowerSync | SQLite replication/client queue and checkpoints | Backend write validation, conflicts and Go-service integration | Evaluate before expanding offline scope |
| Electric | PostgreSQL read-path synchronization | Write path and domain authority remain application concerns | Candidate for future web replicas |
| Yjs/Automerge document collaboration | Concurrent document editing | Claims, permissions, budgets and workflow invariants | Later descriptions/docs only, if needed |

PowerSync's [client architecture](https://docs.powersync.com/architecture/client-architecture) explicitly calls an application-provided upload function. Electric's [write guide](https://electric.ax/docs/sync/guides/writes) distinguishes read-path sync from application-defined writes. Neither removes the need for authoritative issue claims or review decisions. Do not put a second independently managed SQLite database in the renderer just to use an SDK.

Offline shared clients may save drafts and queue ordinary edits; claims, run dispatch, membership changes and acceptance require the authority to confirm them. No CRDT can make two disconnected exclusive claims both valid. Realtime messages are wake-up hints, not the durable record.

Use revision preconditions and idempotent commands; concurrent descriptions create recoverable conflicts rather than silent overwrite. Assign feed positions under a workspace serialization/commit discipline. A bare PostgreSQL sequence is not commit order: [sequence updates have special transaction semantics](https://www.postgresql.org/docs/current/transaction-iso.html). Permission removals and deleted rows require replica invalidation/tombstones; snapshots need a consistent cursor and replay boundary.

## 7. Marketplace infrastructure choice

Start with an open JSON Schema, `.tiimi-theme` packages, immutable versioned artifacts, a signed public catalog and a small validation/publishing CLI. Build the consumer browse/install/update experience into the Mac app. Initial submissions can be reviewed through a repository workflow before a self-service publisher portal is ready. This is a real marketplace delivery path, not a promise to stop at local color settings.

VS Code's [theme contribution model](https://code.visualstudio.com/api/extension-guides/color-theme) separates theme data from editor behavior. [Open VSX](https://github.com/eclipse-openvsx/openvsx) provides a full extension registry with publishing/namespace machinery. Borrow product concepts, but do not run its entire registry stack solely to distribute Tiimi appearance data. VS Code packages are not automatically compatible with our tokens or permissions; importing them requires explicit mapping and license review.

See [the theme and marketplace specification](tiimi-theme-marketplace.md) for package schema, install state machine, visual slots, publisher flow and acceptance tests.

## 8. Operational cost and verification

No current vendor price or dollar forecast is assumed. The Mac app needs release hosting, signing credentials, CI and update metadata, but no per-user database server for local work. The public theme catalog primarily consumes storage/download traffic. Hosted teams add API compute, database/storage, authentication, mail, backups and support. Agent-provider spending is a separate ledger from Tiimi infrastructure and subscriptions.

Before hosted launch, model a small pilot and a 10× scenario using measured issue/event/attachment rates, egress, realtime connections and retention. Obtain current vendor quotes then. Avoid Kubernetes, a data warehouse, Redis and a general workflow engine until a measured need exists; one Go service plus durable DB jobs is sufficient as the initial architecture.

Test restoring both database and attachments. Supabase [database backups exclude Storage objects](https://supabase.com/docs/guides/platform/backups), so one backup switch is not a complete recovery strategy. Use redacted logs and opt-in diagnostics; task bodies and raw transcripts are not default analytics payloads.

The stack decision is ready to start P0. The remaining questions are measurable engineering gates, not a reason to reopen the approved visual design.
