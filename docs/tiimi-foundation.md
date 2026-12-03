# Tiimi foundation preview

This is an implemented P0 vertical slice, not the public tracker release. It provides a native notebook shell, persisted draft capture/editing, a paginated list and compact draft/triage board, local text search, and matching experimental CLI operations. It uses real SQLite data. Full workflows, legacy migration, agent credentials/MCP, reviews, usage accounting, marketplace and hosted teams are not implemented here.

## Build and run

Verified toolchain: Go 1.27.3, Node 25.2.0, pnpm 10.10.0, Wails 3.1.0, React 19.3.1, Vite 8.3.8, TypeScript 5.9.3, modernc SQLite 1.44.3. Exact JS dependencies and Go sums are checked in. Xcode command-line tools and CGo are required for the native shell. The existing CLI stays CGo-free.

From the repository root:

```sh
go test ./...
sh scripts/build-desktop.sh
open dist/Tiimi-Preview.app
```

The app uses `~/Library/Application Support/Tiimi-P0`, separate from `~/.tk`. Its adjacent `tk-service` helper starts on demand and persists after closing the window. No login service is installed. The build uses local ad-hoc signing; it is **not** a notarized distribution, and a local build never updates itself. Release builds that can update themselves come from `scripts/release-desktop.sh` (see [releasing and updating](tiimi-release.md)). A Developer ID identity exists on the reference machine, but no external publication or notarization submission was performed.

For an explicit scratch directory, start the service in a terminal:

```sh
go run . tiimi serve /tmp/tiimi-scratch
```

Then run the desktop executable with `--workspace /tmp/tiimi-scratch`. Stop the foreground service with Ctrl-C. Do not open a live legacy store as a scratch directory.

## Shared CLI protocol

The experimental namespace avoids changing existing tk command semantics. All call results are JSON, and all mutation inputs come from stdin:

```sh
go run . tiimi call /tmp/tiimi-scratch hello
printf '%s' '{"operationId":"capture-example-001","title":"Investigate login expiry","description":"Reproduce and record expected behavior."}' | go run . tiimi call /tmp/tiimi-scratch issues.create
printf '%s' '{"text":"login","limit":50,"offset":0}' | go run . tiimi call /tmp/tiimi-scratch issues.search
printf '%s' '{"id":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch issues.get
printf '%s' '{"operationId":"edit-example-001","id":"TI-1","expectedRevision":"1","title":"Investigate session expiry"}' | go run . tiimi call /tmp/tiimi-scratch issues.update
printf '%s' '{"after":"0"}' | go run . tiimi call /tmp/tiimi-scratch changes
```

Service control and change subscriptions:

```sh
go run . tiimi status /tmp/tiimi-scratch      # instance, uptime, epoch, schema, waiters
go run . tiimi stop /tmp/tiimi-scratch        # graceful: releases subscribers, drains, exits
printf '%s' '{"after":"0","timeoutMs":20000}' | go run . tiimi call /tmp/tiimi-scratch changes.wait
```

`changes.wait` returns as soon as a change commits, or empty after the timeout (max 25 s); ask again with the last cursor. If it answers `cursor_reset`, the database was replaced: reload current data and resume from the returned `head`. The desktop app restarts its helper automatically if it dies; `service.*` calls never do.

Use a new operation ID for a new command and the same ID/input when retrying an uncertain result. A stale edit returns `revision_conflict`. See [ADR 0001](adr/0001-local-authority.md) for trust, receipt and query semantics; Go contracts are in `internal/domain`, frontend contracts in `packages/client`.

## Issue model and readiness (experimental)

Create with a type and priority, assign roles, and ask whether it is ready; the answer names every missing field. Status never changes through an edit, only through `issues.transition`.

```sh
printf '%s' '{"operationId":"t-001","title":"Keep sessions alive","type":"story","priority":"high"}' | go run . tiimi call /tmp/tiimi-scratch issues.create
printf '%s' '{"id":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch issues.readiness      # ready, missing[], blocked, executable
printf '%s' '{"operationId":"t-002","id":"TI-1","expectedRevision":"1","ownerId":"<person id>","executorId":"<person or agent id>","acceptance":["Survives restart"],"storyPoints":3}' | go run . tiimi call /tmp/tiimi-scratch issues.update
printf '%s' '{"operationId":"t-003","id":"TI-1","expectedRevision":"2","to":"ready"}' | go run . tiimi call /tmp/tiimi-scratch issues.transition
printf '%s' '{"operationId":"t-004","fromId":"TI-1","toId":"TI-2","kind":"blocks"}' | go run . tiimi call /tmp/tiimi-scratch issues.link
printf '%s' '{"operationId":"t-005","id":"TI-2","expectedRevision":"2","top":true}' | go run . tiimi call /tmp/tiimi-scratch issues.reorder
printf '%s' '{"text":"","priority":"high","sort":"rank","limit":50,"offset":0}' | go run . tiimi call /tmp/tiimi-scratch issues.search
```

A person-executed leaf needs `storyPoints` to be Ready; agent-executed work needs `acceptance`, `context`, `validationPlan` and `executionPolicy` (`review-gated`) instead, plus `repository` and `baseRef` when `workKind` is `coding`. Starting and finishing work are not available yet.

## Teammates (experimental)

People and agents are teammates with permanent IDs. An agent has a human steward and a declared execution profile; changing its model adds a profile revision rather than editing the old one. Profiles are *declared* (`verified` is always false): nothing here connects to or launches an agent.

```sh
printf '%s' '{}' | go run . tiimi call /tmp/tiimi-scratch teammates.list
printf '%s' '{"operationId":"a-001","name":"Atlas","role":"Backend","profile":{"harness":"claude-code","provider":"anthropic","model":"claude-sonnet","maxConcurrent":1}}' | go run . tiimi call /tmp/tiimi-scratch teammates.create_agent
printf '%s' '{"operationId":"a-002","id":"<agent id>","profile":{"harness":"claude-code","provider":"anthropic","model":"claude-opus"}}' | go run . tiimi call /tmp/tiimi-scratch teammates.set_profile
printf '%s' '{"id":"<agent id>"}' | go run . tiimi call /tmp/tiimi-scratch teammates.profiles      # every revision, newest first
printf '%s' '{"operationId":"a-003","id":"<agent id>","reason":"retired"}' | go run . tiimi call /tmp/tiimi-scratch teammates.deactivate   # ends its claims, lists work to reassign
```

Deactivated teammates stay in history and cannot act, claim or be assigned new work. Agents cannot yet connect as themselves (that is B029), so these commands are run by the local person.

## Connecting an agent (experimental)

An agent works as its own identity with a credential a person issues. The token is shown once; store it like any API token.

```sh
# A person creates the agent and issues it a credential (default scopes: read, create, update, claim)
printf '%s' '{"id":"<agent id>","label":"this Mac / claude-code","expiresInDays":30}' | go run . tiimi call /tmp/tiimi-scratch teammates.issue_credential
# add "scopes":["issues:read","issues:create"] to narrow it, or "issues:transition" to widen it

# The agent's process then needs only the environment variable. The CLI acts as the agent, never as the person.
export TIIMI_CREDENTIAL='tmi_…'
go run . tiimi call /tmp/tiimi-scratch hello                      # who am I, which scopes, which methods may I call
printf '%s' '{"operationId":"a-1","title":"Login times out","type":"bug"}' | go run . tiimi call /tmp/tiimi-scratch issues.create
printf '%s' '{"operationId":"a-2"}' | go run . tiimi call /tmp/tiimi-scratch issues.claim_next

# A person revokes it; the agent's next request fails.
printf '%s' '{"operationId":"r-1","credentialId":"<id>","reason":"laptop lost"}' | go run . tiimi call /tmp/tiimi-scratch teammates.revoke_credential
```

Agents can search, read, create, update, claim and release work within their scopes. They can never manage teammates or credentials, back up, export, import or control the service. A credential that does not authenticate is an error, never the person's access. **This is not a sandbox:** an agent runs as your OS user, so treat the credential like any API token and see ADR 0001 for the limits.

## Attempts (experimental)

An attempt records one execution of a claimed issue. It freezes the brief and the agent's profile, collects progress, questions and sessions, and ends without moving the issue. A finished attempt is not an accepted one.

```sh
# the agent, holding a claim
printf '%s' '{"operationId":"s-1","issueId":"TI-1","claimId":"<claim id>","generation":"1","sessions":[{"harness":"claude-code","externalId":"sess-42","externalUrl":"https://example.com/s/42"}]}' | go run . tiimi call /tmp/tiimi-scratch attempts.start
printf '%s' '{"operationId":"p-1","attemptId":"<attempt id>","kind":"progress","text":"reproduced the bug"}' | go run . tiimi call /tmp/tiimi-scratch attempts.record
printf '%s' '{"operationId":"f-1","attemptId":"<attempt id>","outcome":"succeeded","summary":"…"}' | go run . tiimi call /tmp/tiimi-scratch attempts.finish
# anyone with read access: what happened, and what a worker taking over should know
printf '%s' '{"id":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch attempts.context
# a person answers a question the attempt is waiting on, or cancels it
printf '%s' '{"operationId":"a-1","attemptId":"<attempt id>","questionId":"<event id>","text":"Yes"}' | go run . tiimi call /tmp/tiimi-scratch attempts.answer
```

When a claim ends for any reason its running attempt becomes `interrupted`; start a new attempt with `"resumeFrom"` to continue. Late reports are kept and flagged. Tiimi records what a worker reports; it does not verify a session exists or launch anything.

## Review (experimental)

A worker submits finished work with evidence; a person decides. Finishing an attempt is not submitting, and submitting is not acceptance.

```sh
# the agent: after finishing the attempt as succeeded, submit with evidence (an agent must include a check; coding work also a commit)
printf '%s' '{"operationId":"r-1","attemptId":"<attempt id>","summary":"…","handoff":{"done":"…","next":"…","failedApproaches":["…"]},"evidence":[{"kind":"check","label":"unit tests","result":"pass","command":"go test ./..."},{"kind":"commit","label":"Fix","repository":"github.com/acme/app","sha":"abc1234"}]}' | go run . tiimi call /tmp/tiimi-scratch reviews.submit
# the person: the inbox (priority, then how long it has waited), then the whole submission
printf '%s' '{"state":"pending"}' | go run . tiimi call /tmp/tiimi-scratch reviews.list
printf '%s' '{"id":"<submission id>"}' | go run . tiimi call /tmp/tiimi-scratch reviews.get
# accept on exactly what was read (the reviewToken from reviews.get); a changed brief or evidence refuses it as stale
printf '%s' '{"operationId":"r-2","submissionId":"<id>","reviewToken":"<token>","note":"Thanks"}' | go run . tiimi call /tmp/tiimi-scratch reviews.accept
printf '%s' '{"operationId":"r-3","submissionId":"<id>","reason":"Please add a regression test"}' | go run . tiimi call /tmp/tiimi-scratch reviews.return
printf '%s' '{"operationId":"r-4","issueId":"TI-1","reason":"Regressed on Safari"}' | go run . tiimi call /tmp/tiimi-scratch reviews.reopen
# stopping without submitting: leave a handoff for whoever picks it up
printf '%s' '{"operationId":"h-1","attemptId":"<attempt id>","done":"…","next":"…","questions":["…"]}' | go run . tiimi call /tmp/tiimi-scratch handoffs.record
```

Only a person accepts, returns or reopens (the issue's reviewer, else its owner), and no agent scope can grant that. Evidence is what the worker reports: Tiimi does not run the checks or verify the commit or link.

## Usage (experimental)

Tokens, not money. Usage is attributed to attempts through the session each attempt is bound to, so bind the session first (`attempts.attach_session`); usage reported earlier is picked up when you do.

```sh
# an agent reports what it used (its source is forced to agent-report; only for its own attempts)
printf '%s' '{"sourceEventId":"turn-1","harness":"claude-code","sessionExternalId":"<session id>","requestId":"msg_01","provider":"anthropic","occurredAt":"2027-01-01T10:00:00Z","shape":"anthropic","usage":{"input_tokens":1200,"cache_read_input_tokens":8000,"cache_creation_input_tokens":300,"output_tokens":450}}' | go run . tiimi call /tmp/tiimi-scratch usage.record
# shapes: canonical, anthropic, openai (input includes cached; output includes reasoning), paperclip (legacy tk)
printf '%s' '{"issueId":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch usage.summary        # or {"attemptId":"…"}
printf '%s' '{"unattributed":true}' | go run . tiimi call /tmp/tiimi-scratch usage.events      # what could not be placed, with the reason
# a person fixes where an event is charged (reason required; recorded, never edited in place)
printf '%s' '{"operationId":"u-1","eventId":"<event id>","attemptId":"<attempt id>","reason":"pairing session"}' | go run . tiimi call /tmp/tiimi-scratch usage.allocate
# bring legacy tk usage into the ledger (raw rows are kept)
printf '%s' '{"operationId":"u-2"}' | go run . tiimi call /tmp/tiimi-scratch usage.normalize_legacy
```

Reading a summary: `unknown` says how many events did not report a category and `complete` is false when any did, so a total is never mistaken for the whole story; `contained` counts events a parent's inclusive report already covered; `conflicts` counts events where sources disagreed (the most trusted source's numbers are shown, never a sum). Reasoning tokens are part of output and are not added again. There is no cost yet (B032), and nothing collects usage automatically yet (B026): usage comes from an agent's own report, a person, or the legacy import.

## Backup, restore and export (experimental)

```sh
go run . tiimi backup  /tmp/tiimi-scratch     # verified, consistent backup (service running)
go run . tiimi backups /tmp/tiimi-scratch
go run . tiimi export  /tmp/tiimi-scratch     # lossless JSON + issues CSV, credentials/internals excluded
go run . tiimi restore /tmp/tiimi-scratch <id> [--apply]   # preview; --apply needs the service stopped (tk tiimi stop)
```

See [Tiimi data safety](tiimi-recovery.md) for what is protected, how restore works, what it rewinds, and what to do with a backup from a newer Tiimi.

## Claims (experimental)

Starting work is claiming it. Only the assigned executor can claim Ready, unblocked, non-container work; the claim is a lease that must be kept alive with heartbeats and carries a fencing token.

```sh
printf '%s' '{"operationId":"c-001","id":"TI-1","leaseSeconds":600}' | go run . tiimi call /tmp/tiimi-scratch issues.claim
printf '%s' '{"operationId":"c-002"}' | go run . tiimi call /tmp/tiimi-scratch issues.claim_next      # highest-priority eligible work assigned to you
printf '%s' '{"id":"TI-1","claimId":"<claim id>","generation":"1"}' | go run . tiimi call /tmp/tiimi-scratch issues.heartbeat
printf '%s' '{"operationId":"c-003","id":"TI-1","claimId":"<claim id>","generation":"1","reason":"pausing"}' | go run . tiimi call /tmp/tiimi-scratch issues.release
printf '%s' '{"id":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch issues.claims                   # current and past claims
```

Retrying a claim with the same `operationId` returns the original claim. A lease that runs out, a release, a reassignment or a cancel ends the claim and returns the issue to Ready (or Triage if it no longer qualifies). A person can free a dead worker's claim by adding `"force":true` to a release. Agents authenticate as their own identity once agent credentials exist (B024); until then only the local person can connect.

## Descriptions, files and kept drafts (experimental)

An issue's description is Markdown ("Tiimi Markdown"): headings, **bold**, *italic*, `code`, code blocks, lists, `- [ ]` checklists, quotes, [links](https://example.com) and attached files. Write and Preview show the text and how it will look. Raw HTML and images from the web are shown as text, never run or loaded, and web links open in your browser, not in the app.

- **Files:** attach with ATTACH FILES, or paste or drop into the description: images, PDF, text, Markdown, CSV, JSON or ZIP, up to 10 MB each. The type is read from the content. Files live in the workspace database, so backups carry them; detaching keeps the file.
- **Kept drafts:** unsaved edits are kept as you type ("Draft kept at …") and offered back if the app stops or the issue is closed. Nothing is part of the issue until you save.
- **For agents and the CLI:** the description is the Markdown; `attachments.list` / `attachments.get` (MCP `tiimi_attachments_*`) read files, and `attachment:<id>` in a description names one.

## Search and the issue list (experimental)

The Issues list searches on this Mac with no model and no network. Type words (every one must appear in the title or context; the last can be the start of a word) or an issue number, and narrow with Status (or "Open"), Type, Priority, Owner and Who does it. Matched words are marked. Save a search as a **view** for the workspace; "me" in a view means whoever opens it. The list draws only the rows in view and loads more as you scroll. Keys: `/` search, Up and Down, Page Up and Down, Home and End to move, Enter to open, Escape to clear.

```sh
echo '{"text":"login","open":true,"executorId":"me","limit":20,"offset":0}' | go run . tiimi call <data dir> issues.search
echo '{}' | go run . tiimi call <data dir> search.status    # is text search complete?
echo '{}' | go run . tiimi call <data dir> search.rebuild   # rebuild it from the issues (a person only)
echo '{}' | go run . tiimi call <data dir> views.list
```

## Workspaces (experimental)

A workspace is a private folder on this Mac with its own database and service; there is no account. With no workspace open, the app shows a first-run screen: create one by name, open a folder (a workspace folder, or an empty folder to start one in), or start from a Tiimi backup. The workspace name in the header leads to the **Workspaces** page, where you switch, rename, or forget a workspace. Forgetting only takes it off the list; its folder is kept.

- This Mac's list is `~/Library/Application Support/Tiimi/workspaces.json`, and new workspaces go in `~/Library/Application Support/Tiimi/w/`. A workspace's name is stored in its own data.
- At launch the app opens `-workspace <folder>` if given, else the last workspace used, else the preview workspace from earlier builds (`Tiimi-P0`, adopted once), else the first-run screen. A missing workspace is reported and never recreated empty.
- Switching reloads the window, so nothing from the previous workspace carries over. A request meant for another workspace is refused by the service.
- A workspace folder must be private (`chmod 700`), and its path short enough for macOS to serve it (at most 103 characters including `/service.sock`).

## Backlog and triage (experimental)

The **Backlog** tab (second to last) is work not yet committed, highest priority first. Its tab shows how many reports are waiting in Triage.
- **Views:** Triage (new reports from agents and quick captures), Drafts (accepted, being prepared), Ready (passes readiness, in no sprint) and Deferred.
- **Deciding on an issue:** choose it to preview it and decide:
  - **ACCEPT** makes it a draft in the backlog.
  - **MOVE TO READY** is enabled once readiness passes; the preview lists what is missing.
  - **DEFER…** hides it until a date, when it returns to Triage by itself.
  - **DECLINE…** cancels it with a reason, which stays on the issue.
  - **DUPLICATE OF…** folds it into the issue it repeats.
  - **ADD TO SPRINT…** plans Ready work.
  - Type, priority and owner can be set in place, and TOP/UP/DOWN order work within its priority.
- **Who decides:** declining, deferring and planning are a person's decisions. An agent reads the backlog and sees the decisions in `issues.provenance`, without being able to make them.
- **Several at once:** tick rows, or press x on a row, and the bulk bar applies a decision to all of them. Anything that fails stays ticked, with the reason.
- **Order:** drag a row, or press Alt+↑ / Alt+↓, to order work within its priority.
- **SPLIT…** breaks an issue into children, one per line, created together as drafts under it (`issues.split`).
- **Deferrals and time zones:** a deferral is a day in your time zone, and it ends at the start of that day there: the same moment for everyone. The preview shows the zone when it is not yours.
- **Search:** the `deferred` filter is `hide` (the triage queue) or `only`; a deferred Triage issue has `deferredUntil` and `deferredTimezone`.

## Commands, quick capture and links (experimental)

- **Command palette (⌘K, or File › Command Palette…):** type to find a command, an issue by number or words, or choose "Create an issue: …" to capture what you typed. Arrow keys move, Enter runs, Escape closes and puts focus back where it was. Commands depend on where you are; "Copy link to TI-12" appears only while an issue is open. In the description editor ⌘K still inserts a link.
- **Quick capture (⌃⌥T from any app while Tiimi runs, or File › Capture an Issue…):** a title and optional context, saved as a draft. If macOS will not give Tiimi the shortcut (another app has it), Help › Keyboard Shortcuts says so; the menu item still works.
- **Shortcuts:** `c` new issue, `/` search, `⇧?` the list of every shortcut. A single-key shortcut never fires while you type in a field, and none fires under an open dialog. All shortcuts live in one table (`packages/ui/commands.ts`), and a test fails if two answer the same key in the same place or one takes a key macOS or text editing needs.
- **Links:** `tiimi://w/<workspace id>/issue/TI-12` opens an issue (the palette's "Copy link" writes this form); `tiimi://issue/TI-12` opens it in the current workspace; `tiimi://capture?title=…&description=…` opens the capture box filled in, and nothing is saved until you save it; `tiimi://inbox` and the other screen names open a screen. A link for another workspace asks before switching. A link Tiimi cannot read is refused with the reason, never guessed at.
- **Text size:** View › Zoom In (⌘+), Zoom Out (⌘−) and Actual Size (⌘0) scale the whole window, text and layout together. Every screen is checked at 200% (see Fixtures and verification). The size is not yet remembered between launches.
- **Addresses:** moving to another screen sets the window title, moves focus to the screen's heading and announces it. An address the app does not have shows "page not found" instead of the issue list.

## Metrics and the Analytics tab (experimental)

Delivery, review, agent, commitment, usage, cost and forecast figures for a window, computed from recorded events. Each figure can be listed as the records behind it. The **Analytics** tab shows them with filters, charts that write every number as text, a list of the issues behind each figure, and DOWNLOAD CSV (the window, the filters and every figure with its definition). Definitions: [metric definitions](tiimi-metrics.md).

```sh
echo '{"from":"2026-11-01T00:00:00Z","to":"2026-12-01T00:00:00Z"}' | go run . tiimi call <data dir> metrics.query
echo '{"from":"2026-11-01T00:00:00Z","to":"2026-12-01T00:00:00Z","metric":"accepted"}' | go run . tiimi call <data dir> metrics.records
echo '{}' | go run . tiimi call <data dir> metrics.definitions
```

- **Window and filters:** the window includes `from` and excludes `to`, and covers at most 366 days. `projectId`, `type` and `executor` (`human` or `agent`, meaning who did the reviewed work) narrow it.
- **Ratios and spreads:** ratios are `{num, den}`, and durations are milliseconds with percentiles only from 5 measurements up.
- **Units stay apart:** human points never mix with agent work, tokens or money. How an agent's run ended is separate from whether a person accepted the work.
- **Two kinds of cost:** "Usage" is what was incurred inside the window. "Cost of accepted work" is the whole recorded cost of the issues accepted in it.
- **Agents read the same figures** with `issues:read` (MCP `tiimi_metrics_query`, `tiimi_metrics_records`, `tiimi_metrics_definitions`). There is no ranking of people, agents or models.

## Importing from GitHub or Linear (experimental)

**Step by step for a person moving over: [moving your work into Tiimi](tiimi-migration.md)** (the export commands, what the preview shows, what to do afterwards, and what to do when something is refused). The same steps are shown on the Import screen. The rest of this section is the reference.

Bring issues in from a file you saved from the tracker. Tiimi reads the file; it never connects to GitHub or Linear and never changes them, and it asks for no tracker credential.

```sh
# preview (writes nothing): what would be created, changed, left alone, kept as Tiimi's copy and skipped
go run . tiimi import <data dir> github issues.json
# apply exactly the preview it just showed (repeating the same file is a no-op)
go run . tiimi import <data dir> github issues.json --yes
# optional mapping: {"sourceRef":"owner/name","projectId":"…","statuses":{"open":"draft"},"identities":{"alice":"<person id>"},"types":{"label":"bug"},"priorities":{"label":"high"}}
go run . tiimi import <data dir> linear linear.json options.json --yes
```

The **Import** button in the app does the same: choose a file, read the preview, adjust where a state lands or who owns an assignee's issues (the preview refreshes), then confirm.

- **Imported work is never Ready, In progress or In review.** Open work lands in Triage (or Draft if you map it so); closed work lands as Done or Canceled. A person makes it Ready, so an imported issue is not claimable until then.
- **Nothing is lost and nothing is cut short.** Each issue keeps the source's whole record; fields Tiimi has no place for (comments, milestones, relations, labels beyond type and priority) are listed in the preview. A record too large to import whole is skipped with its reason, never truncated. Pull requests are skipped and counted.
- **Repeating is safe.** The same file is the same import. If the source changed, an issue nobody has touched in Tiimi follows it; one that was edited or claimed keeps Tiimi's copy, the newer source record is stored beside it, and the issue says "changed at the source".
- **People are never created from names.** An assignee becomes the owner only if you map it to an existing person.
- **Jira and Paperclip are not importable into Tiimi.** The `tk` command line keeps working with both as before.
- **Limits:** files only (no fetch, no live or two-way sync, no deletion sync); GitHub's REST issue shape (not `gh issue list --json`); at most 5,000 records, 16 MiB per file; comments and relations are kept in the record, not imported as comments or links. See the backlog entry for B049 for the whole list.

## Importing an existing tk store (experimental)

Always preview first. The source is only read; nothing is imported until you run `legacy.import`.

```sh
printf '%s' '{"sourceHome":"/Users/you/.tk"}' | go run . tiimi call /tmp/tiimi-scratch legacy.preview
printf '%s' '{"sourceHome":"/Users/you/.tk"}' | go run . tiimi call /tmp/tiimi-scratch legacy.import
```

Use a scratch workspace, not your only copy of anything: the preview app is not yet a supported authority for real work. Original files are copied with checksums to `imports/<run>/` inside the workspace directory. Imported issues keep their old `LOC-n` identifiers as aliases. `legacy.finalize` (input `{"sourceHome":"…","confirm":"freeze-legacy-store"}`) makes legacy `tk` refuse writes to `local/store.json`; delete `local/MIGRATED_TO_TIIMI.json` to undo. Sessions, the outbox and usage ledgers are not imported, and freezing is refused while any are in flight.

## Updates (experimental)

Settings → This Mac → Updates (people only; agents do not see it). A release build checks once a day for a newer Tiimi on its channel (`stable` or `preview`) and shows a notice and the release notes; **nothing is downloaded or installed without the person**. A check sends Tiimi's version, the channel, `darwin` and the processor type, and nothing from any workspace; it can be turned off on the same screen. A download is verified before it can be used: the archive's Ed25519 signature against the public key built into the app (no unsigned path), then that it is this channel's app at the offered version, has both programs, is code-signed, and (when built with a team) is signed by that Developer team. RESTART TO UPDATE swaps the app in place, restores the old one if anything fails, and the new app replaces the workspace services the old one left running. A local (`dev`) build says it cannot update itself and offers nothing to press. How a release is made, the rollback strategy and what is untested: [releasing and updating](tiimi-release.md). **Limits:** only macOS; no delta updates, no scheduled install time, no "skip this version"; an older release is never offered; the real Developer ID, notarization, Intel and the Gatekeeper first-launch paths were not exercised.

## Screens (experimental)

The desktop app has three screens, reachable from the top navigation or by hash route: Issues (`#/issues`, `#/issues/<id or TI-n>` for one issue's inspector), Usage (`#/usage`), Connections (`#/connections`), Reviews (`#/reviews`, `#/reviews/<submission id>`) and Teammates (`#/teammates`, `#/teammates/<id>`). Each reads and writes through the same local service as the command line, so what you see is what `tiimi call` would return. On the board, drag a card, or focus it and use Alt+arrow keys (up/down reorder inside the priority group, left/right change column); tick cards for a bulk move. Other sections shown in the navigation are planned and disabled.

Unit and component tests: `pnpm --dir apps/desktop test` (Vitest, jsdom, Testing Library; a fake client stands in for the service). Type-check: `pnpm --dir apps/desktop exec tsc --noEmit`. The visual fixture (`pnpm --dir apps/desktop fixture`) now carries sample teammates, submissions and usage so every screen can be looked at without a workspace.

## Connections and usage collection (experimental)

Tiimi can read token usage from the session logs Claude Code and Codex write on this Mac. It is off until a person turns it on, it only reads sessions that have been linked to an attempt, and it never keeps what was said.

```sh
# a person adds the connection (default folder), checks it, and enables it once the check reads a real usage record
printf '%s' '{"operationId":"c-1","kind":"claude-code-logs"}' | go run . tiimi call /tmp/tiimi-scratch connections.add
printf '%s' '{"operationId":"c-2","id":"<connection id>"}' | go run . tiimi call /tmp/tiimi-scratch connections.enable   # refused with the reason unless a usage record was read
# link the tool's own session to the attempt that is using it; usage then flows in on its own
printf '%s' '{"operationId":"c-3","attemptId":"<attempt id>","harness":"claude-code","externalId":"<claude session id>"}' | go run . tiimi call /tmp/tiimi-scratch attempts.attach_session
printf '%s' '{"operationId":"c-4"}' | go run . tiimi call /tmp/tiimi-scratch connections.scan   # collect now instead of waiting
printf '%s' '{"issueId":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch usage.summary
```

A connection reads as available only after a usage record was parsed from a real log. If a tool changes its format, the next check says "format not understood" and collection stops. Removing a connection keeps the usage already collected. See the support matrix in the [backlog](tiimi-implementation-backlog.md) for exactly what each tool provides.

## Cost estimates (experimental)

Cost is derived from recorded tokens with a dated rate card; it is an estimate of API list price, never an invoice, and it always says how it was worked out.

```sh
printf '%s' '{}' | go run . tiimi call /tmp/tiimi-scratch usage.cost                      # the whole workspace
printf '%s' '{"issueId":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch usage.cost      # or {"attemptId":"…"}
printf '%s' '{}' | go run . tiimi call /tmp/tiimi-scratch pricing.rates                   # the card (version, check date, sources) and your rates
# state a rate the card lacks (or your own price); a note saying where it comes from is required, and history is re-priced
printf '%s' '{"operationId":"p-1","provider":"anthropic","model":"claude-new","base":{"input":"3","cacheRead":"0.3","cacheWrite5m":"3.75","cacheWrite1h":"6","output":"9"},"note":"price page"}' | go run . tiimi call /tmp/tiimi-scratch pricing.set_rate
printf '%s' '{"operationId":"p-2","provider":"anthropic","model":"claude-new"}' | go run . tiimi call /tmp/tiimi-scratch pricing.clear_rate
```

Reading a result: `status` is `complete`, `partial` (the amount is a floor: "at least") or `unpriced` (no number at all); `none` means no usage, not a zero cost. Each model lists the rate that priced it (list price with its source and check date, or "your rate") or the reasons it could not be priced. Requests in modes the card does not model (fast, priority, regional multipliers) are left unpriced and named. The Usage screen (`#/usage`) shows the same with rate entry.

## Forecasts (experimental)

A forecast is an expectation of how much a task will consume in total. It is optional, never needed for Ready, never derived from story points, and kept apart from what was recorded and from cost.

```sh
printf '%s' '{"issueId":"TI-1"}' | go run . tiimi call /tmp/tiimi-scratch forecasts.get            # current, original plan, history, proposals, observed use and where it stands
printf '%s' '{"operationId":"f-1","issueId":"TI-1","kind":"manual","tokens":{"low":40000,"likely":60000,"high":90000},"confidence":"medium","assumptions":["one review round"]}' | go run . tiimi call /tmp/tiimi-scratch forecasts.set
printf '%s' '{"operationId":"f-2","issueId":"TI-1","kind":"unknown"}' | go run . tiimi call /tmp/tiimi-scratch forecasts.set        # "I cannot say yet" is a record, not a gap
# revising needs a reason, and the original plan is kept
printf '%s' '{"operationId":"f-3","issueId":"TI-1","kind":"manual","tokens":{"likely":120000,"high":200000},"reason":"scope grew"}' | go run . tiimi call /tmp/tiimi-scratch forecasts.set
# "basis":"remaining" means "this much more, on top of what has been used"; it is added to the use observed when it was written
# an agent can only propose; a person adopts or dismisses
printf '%s' '{"operationId":"f-4","id":"<proposal id>","note":"agreed"}' | go run . tiimi call /tmp/tiimi-scratch forecasts.adopt
printf '%s' '{"operationId":"f-5","id":"<proposal id>"}' | go run . tiimi call /tmp/tiimi-scratch forecasts.dismiss
```

Reading it: `assessment.position` is `none`, `unknown`, `within`, `over_likely` or `over_high`; `observed.complete` false means observed use is a lower bound and "within" is not a promise. `cost` sets your dollar forecast beside the rate-card estimate of recorded usage; they are different measures and neither is billing. The issue's detail screen shows the same, with the history and any open proposals.

## Budgets (experimental)

A budget warns when measured use reaches a line. It cannot stop anything: Tiimi sees usage after it happens, with a delay.

```sh
printf '%s' '{"operationId":"b-1","scope":"workspace","metric":"tokens","window":"month","limit":"5000000","warnPercent":80,"timezone":"Europe/London","note":"November"}' | go run . tiimi call /tmp/tiimi-scratch budgets.set
printf '%s' '{"operationId":"b-2","scope":"agent","scopeId":"<agent id>","metric":"estimated_cost","window":"week","limit":"25.00"}' | go run . tiimi call /tmp/tiimi-scratch budgets.set
printf '%s' '{"operationId":"b-3","scope":"issue","scopeId":"TI-12","metric":"tokens","window":"lifetime","limit":"500000"}' | go run . tiimi call /tmp/tiimi-scratch budgets.set
printf '%s' '{}' | go run . tiimi call /tmp/tiimi-scratch budgets.list      # each policy, where it stands now, and what it can and cannot do
printf '%s' '{}' | go run . tiimi call /tmp/tiimi-scratch budgets.alerts    # warnings raised so far, unacknowledged first
printf '%s' '{"operationId":"b-4","id":"<alert id>"}' | go run . tiimi call /tmp/tiimi-scratch budgets.ack
printf '%s' '{"operationId":"b-5","id":"<budget id>"}' | go run . tiimi call /tmp/tiimi-scratch budgets.retire
```

Scopes: `workspace`, `agent` (an agent's own attempts), `issue`. Metrics: `tokens` (input of every kind plus output) or `estimated_cost` (the rate-card estimate, never billing). Windows: `lifetime`, or calendar `day`, `week` (from Monday) and `month` in the policy's time zone. Setting a policy for something that already has a live one retires the old one and links the replacement. A level is `ok` only when everything was measured; below the line with some use unmeasured is `unverified`. A background pass raises each warning once per level per window. The Usage screen shows budgets and warnings, with a count on its tab.

## Custom fields (experimental)

The **Fields** tab defines typed fields beyond the built-in ones, and the issue inspector shows the ones that apply to the issue's type under "Custom fields".

- **Types.** Text, number, yes/no, date, one choice, several choices and web address. A web address must be http or https. A date is a real calendar date. Clearing a value removes it; "no" and zero are real answers.
- **Stable IDs.** Every field and every choice has an ID that never changes (`cf_…`, `o_…`). Renaming a field or a choice changes only what people read, so saved views and agents' calls keep working. Agents and the command line set values by ID.
- **The type cannot be changed.** That would reinterpret values people already entered. If a field is wrong, archive it and add another.
- **Archive and retire.** Archiving a field hides it and keeps every stored value (shown read-only on the issues that have one); restore brings it back. Retiring a choice keeps the values already stored and stops it being picked again.
- **Rules.** A field can be required before an issue is Ready, for all work or only work a person or an agent executes, and can apply to only some issue types. A required field appears in readiness as `customFields.<id>`, in the same list as any built-in requirement, and moving an issue to Ready is refused the same way from the desktop, the command line and an agent. There are no scripts and no formulas.
- **Who.** Only a person defines or changes fields. Agents can read the schema (`schema.describe`, `fields.list`) and set values, except on a field marked "agents may not change". A new issue gets the default of each field that applies to its type.
- **Search.** `issues.search` accepts `fieldId` and `fieldValue` for an exact match on one field (a choice's ID, `true`/`false`, a number, a word for text, or one chosen option of a multi-choice field).
- **Limits.** This is the first slice of B028 (task templates followed; see below): no rule templates, no person or reference fields, no import mapping, no bulk edit, no filter in the list screen yet (search by field is available through the service), and defaults can be set through the service but not yet from the Fields tab. Custom values are not part of the brief an agent is frozen with. At most 100 fields per workspace.

## Readiness rules and rule templates (experimental)

On the **Fields** page, below the fields, is **Readiness rules**: extra requirements a person adds for work to be Ready, on top of the built-in ones. The full design is in [readiness rules](tiimi-readiness-rules.md).

- **A rule only adds.** It cannot remove or relax a built-in requirement, it grants nothing, and it is data: a name, *when it applies*, *what must be filled in* and an optional note. There are no scripts and no formulas.
- **When it applies** is up to five groups, all of which must match (within a group, any one): issue types, who executes (a person or an agent), kind of work (coding or other), priority and projects. An empty group matches anything. A rule applies to work that can be executed; epics and issues with children are ready through their children.
- **What must be filled in** is one to ten of: description, acceptance criteria, context, validation plan, repository, base revision, story points, project, milestone, reviewer, or any custom field. Something the built-in rules already require is not repeated.
- **Everyone gets the same answer.** Readiness is worked out in one place, so the screen, the command line, agents and the claim check agree. Each requirement a rule adds appears in the readiness result under the same field id as any other, with the id of the rule behind it, so an agent can read which rule asks and fix it. Agents read the active rules in `schema.describe` and `rules.list`; they cannot define or change one.
- **Saving a rule says what it means.** The result says how many issues that are Ready now would no longer pass, with examples. They stay Ready (nothing is demoted), but a claim is refused for each until it passes, which is where a rule has teeth. The rule is saved either way.
- **Lifecycle.** Rules are archived and restored, never deleted; every change is an append-only event; edits are revision-checked; names are unique among active rules (case does not matter); at most 100 per workspace including archived ones. A rule that asks for a custom field that was later archived keeps working for its other fields and is marked *Needs attention*.
- **Rule templates.** Six ready-made rules ship with the app (estimate agent work too; agent work names a reviewer; bugs say how to reproduce; work belongs to a project; a person's coding work names its repository; urgent work has a plan). Adding one creates an ordinary rule you can edit, rename or archive; it records which template and version it came from and is otherwise independent, so a later app version never changes a rule you already added. Templates use built-in fields only, so they work in any workspace.
- **Limits.** Rules apply only to entering Ready: no rules for review, done or sprint commitment. No conditions on custom field values or on other issues, no rule that forbids something, and no automatic action. Presets do not cover custom fields. The impact count looks at the first 2,000 Ready issues.

## Task templates (experimental)

A template fills in the parts of a new issue that are the same every time. The **Templates** tab defines them, and the new-issue sheet offers "Start from" when there are any.

- **What a template holds.** An issue type, a title prefix (such as "Bug:"), a description to start from, a priority, acceptance criteria, context, a validation plan, custom field values and, optionally, a project. That is the whole list.
- **What it cannot hold.** Who owns, executes or reviews the work, its status, points, execution policy, forecast, budget, claim or credential. A template cannot grant authority or commit resources, and nothing in the form, the request or the table has a place to put one.
- **What you write wins.** Anything you type in the new issue replaces what the template would have filled in. A title that already starts with the prefix is not prefixed again. Naming a different type than the template's is refused.
- **It is just filing.** Starting from a template is `issues.file` with `templateId`, so a person's issue is a draft, an agent's goes to Triage, an agent cannot set a field a person locked, and a repeated request returns the first result.
- **Independent afterwards.** The new issue keeps every value it was given. Editing or archiving the template later changes no issue; the issue's provenance only records which template and revision it started from.
- **Who.** Only a person defines, edits, archives or restores templates. Agents read them (`templates.list`, `templates.get`, `schema.describe`) and file from them. Archived templates stay in the list on request and cannot start new work.
- **Limits.** No variables, no child issues or checklists made from a template, no milestone or point defaults, no default template, at most 100 per workspace (archived ones included). Readiness rules and rule templates are in the next section; import mapping belongs with B049.

## Filing work as an agent (experimental)

An agent, or a person, adds work with `issues.file`; it is the counterpart of `issues.create` that records where the work came from.

- **Search first.** The agent searches (`issues.search`), then files. Filing also returns up to five existing issues that share title words (`similar`, each with the words it shares). They are suggestions only: the issue is created either way, and nothing is merged for you. Matching is on plain words, with no stemming or synonyms, so "timeout" and "times out" do not match.
- **Provenance.** Who filed it is taken from the credential, never from the request. An agent may name the run it found the work in (`sourceAttemptId`); that must be its own run. `issues.provenance` returns the filer, the source run's issue, any dedupe key and any merge, and the issue inspector shows it as "Where it came from". An issue made with plain `issues.create` has none and says nothing.
- **Retries.** The same operation ID returns the first result. A filer may also send a `dedupeKey` of its own for a finding; sending it again (even from a new operation, as after a crash) returns the issue already filed, marked `existing`. Another filer's identical key is a different finding.
- **Where it lands.** A person's issue starts in draft; an agent's in triage. An agent may file a child (`parentId`) only under work it holds a claim on or filed itself; a person may file under anything. Hierarchy rules still apply.
- **Errors.** A request with several faults reports all the field faults at once (`details.problems`, each with a field and code). References (parent, source run) are checked in a second pass, so a bad reference can appear only after the field faults are fixed. A failed filing leaves nothing behind, not even a gap in the identifiers.
- **Duplicates.** `issues.merge_duplicate` (duplicate, target, expected revision, reason) cancels the duplicate, links it as a duplicate of the target and records the decision. It is refused once the duplicate has been attempted, claimed, submitted, charged usage, given children or moved past draft, triage or ready, and it cannot target a canceled or already merged issue. An agent may merge away only a draft or triage issue it filed itself. History is kept; a person can reopen the duplicate, and the merge record stays.
- **Rules discovery.** `schema.describe` returns the issue types, priorities, statuses, which status changes this caller may request (and why not, for the others), the readiness requirements by situation, field limits, the filing rules and the methods this caller can call. It is computed from the rules themselves.
- **Limits.** Word-overlap similarity only. The schema has no custom fields yet (B028), and there is no dedicated CLI verb: agents use `tk tiimi call <dir> issues.file` with JSON on standard input. An agent files into triage but nothing yet notifies a person that something new is waiting there (B042).

## Credentials for outside services (experimental)

The Connections screen has a **Credentials** section for secrets that outside services need (a GitHub or Linear token, a T3 sign-in). It is person-only: an agent is not shown it and its calls are refused.

- **Where the secret goes.** Into your Mac's Keychain, and nowhere else. Tiimi's database holds a reference and a label; backups and exports hold no secret and do not list your credentials. If the Keychain cannot be used, adding fails and says so; nothing is ever written to a file instead.
- **What the screen says.** *Stored* means the Keychain has an item under Tiimi's reference. It does **not** mean the service still accepts it, and only the T3 link (below) ever checks a credential against its service; for the others nothing here is a working integration. *Missing: reconnect* means the record exists but the Keychain has nothing (you deleted it in Keychain Access, or the data came from another Mac). *Cannot reach the store* means the Keychain could not be asked.
- **Allowed scopes** are what you say the credential allows. Tiimi has not verified them.
- **Actions.** Add (the secret is typed into a hidden field and cleared as soon as it is sent), replace or reconnect, remove (deletes it from the Keychain, after you confirm; the record's history stays).
- **Command line.** `tk tiimi secret-add <dir> <service> <label> [scope ...]` and `tk tiimi secret-replace <dir> <id>` read the secret from a hidden prompt or a pipe, never from an argument. List and remove: `tk tiimi call <dir> secrets.list` and `secrets.remove`.
- **Limits.** macOS only so far (Windows Credential Manager and the Linux Secret Service are not built). A process running as you can still ask the Keychain for the item, like any app. A locked Keychain that needs a person to unlock it makes the store unavailable until it is unlocked.

## Sprints (experimental)

A sprint is an optional time box over the same issues: a goal, a calendar range of whole days in its own time zone, scope, and capacity a person declares (human points, agent runs and reviews, kept separate and never compared for you). It moves planned, active, closed, never backwards (or planned to canceled), only one sprint is active at a time, and sprints may not overlap in time.

Only a person plans, commits work to, starts, changes, closes or cancels a sprint. Scope is leaf issues only, so a container's children are counted instead of it; finished work is refused; work a person will do needs points before it is committed. Blocked work can be planned and is flagged. Totals keep human points, agent issues, unassigned and blocked apart, and an agent's work has no points.

Starting freezes a commitment snapshot. After that, work added or removed, estimate changes and executor changes on the sprint's issues are recorded as events and listed next to the live totals; the commitment itself is never edited. Closing needs a decision for every unfinished issue (backlog, or a named planned sprint) and writes a summary once: what was committed, added, removed, re-estimated, reassigned, completed, carried and returned, and whether it closed early or late. The closed sprint keeps every membership record. Work accepted after the close is reported separately and read live; it never changes the close, and done work with no review time is counted as unknown.

A day is the day the people in the sprint live: its window is built from the calendar dates in its zone, so a daylight-saving change cannot shift or stretch it. The Sprints tab plans, starts, closes and reports on a sprint. Planning keeps three measures apart (human points, agent readiness and concurrency and budget, and the review queue), each against what a person declared, and every missing prerequisite links to the issue that needs it. Not built: velocity or burn-down, usage or forecast roll-ups, per-team sprints, and drag-and-drop planning.

## Projects and milestones (experimental)

A project is a goal that linked work serves: an objective, an owner (an active person), an optional target day, repository references, a cover (a sticker and a tone from fixed lists) and a health a person sets (on track, at risk, off track) with a note, shown with who set it and when. Nothing derives or predicts health. A milestone belongs to one project, has an optional target day and an outcome: open, reached, or dropped (with a reason). An issue links to at most one project and one of its milestones, and changing the project clears the milestone.

Progress is counted, never stored, and each issue is counted once. Only leaf issues count: an epic or story is shown as "with children, not counted" and never added on top of the work inside it. Canceled issues are shown but are not in the denominator. Points come only from counted issues that have them, and the screen says how many do not. A milestone's issues plus the unplanned ones always equal the project's. It counts issues, not effort, and says so.

Archiving keeps the project, its milestones, its history and every linked issue; archived projects are searchable and exported, and nothing new can be linked to one until it is restored. Projects and milestones are never deleted, and their history is append-only.

**A project is a place to work, with tabs** (`#/projects/<id>`, then `/issues`, `/backlog`, `/insights`, `/history`). *Overview:* progress, where the work stands (the count in each status, who the open work is assigned to, and what is in progress now), health, milestones. *Issues:* the same list and board as the main Issues screen, with the project fixed and a Milestone filter; **+ NEW ISSUE IN THIS PROJECT** files into the project (and into the chosen milestone), and **ADD EXISTING ISSUES…** finds open issues that are not in it and links the ticked ones (an issue that is in another project moves, and loses its milestone there; each issue that cannot be added is listed with its reason, and the rest are still added). *Backlog:* triage, drafts and ready work for this project, with its own counts. *Insights:* the Analytics figures (throughput, cycle time, review, agents, usage and cost) for this project. *History:* the project's change log. An archived project shows its issues but offers neither new work nor adding. Saved views are for the whole workspace and are not offered inside a project.

Only a person creates or changes projects, milestones and health, files into a project from its page, or adds issues to it. Agents read them, see the open ones in the schema, and may link work with `projectId` and `milestoneId`. Not built: burn-up or forecast roll-ups, project documents, per-project access, a project-wide timeline or roadmap, and per-project sprints.

## Inbox (experimental)

An inbox notice says that something concerns you: work was submitted for review, an agent asked a question, new work was filed into triage, a budget is approaching its limit, work was assigned to you, or a person decided on work you submitted. It is written with the change that causes it, once per recipient (a retry cannot notify twice), and never to the person who made the change. Who hears about submitted work is the issue's reviewer, else its owner, else its creator if a person, else every other active person.

Notices also report what happens to the larger things work belongs to: a person changing a project's health (with their note), a milestone being reached, dropped or reopened, and a sprint starting or closing. Those go to the project's owner when it has one, otherwise to every other active person, and never to the person who did it. A notice about an issue shows where the issue sits now (project, milestone, open sprint), read when the list is read. Nothing is raised for dates passing, because nothing here runs unless the service is asked to; mentions wait for comments.

Agents have an inbox for what they need to continue: assignments, answers to their questions, and decisions on their work with the person's reason. It is read with `inbox.list` (or `tiimi_inbox_list` over MCP) and covers only their own notices.

A person can turn a kind off for themselves. That stops new notices of that kind; it does not change the work, which stays visible in Issues, Reviews and Usage. Marking a notice read or handled changes only the notice. Notices are never edited or deleted.

Delivery is in-app. There is no desktop notification, sound, email or mention support yet, and nothing here claims one. Words from a person or agent inside a notice (a question, an answer, a reason) are data, shown as plain quoted text, and an agent is told not to treat them as instructions beyond its task.

## MCP server for agents (experimental)

`tk tiimi mcp <dir>` serves the local work service to an AI tool over MCP on stdin/stdout (newline-delimited JSON-RPC 2.0; protocol versions 2025-06-18, 2025-03-26, 2024-11-05). It acts as one agent: set `TIIMI_CREDENTIAL` to a credential a person issued for that agent. It refuses to run for a person's identity, and the service still decides every call, so the credential's scopes are the limit. A tool is listed only if the credential may call its method; there are no tools for secrets, field definitions, accepting or returning work, credentials, export or backup.

Agents can list teammates (`tiimi_teammates_list`) and read and write comments with mentions (`tiimi_comments_list`, `tiimi_comments_add`); a person mentioned is told in their inbox. Tool schemas are generated from the service's input types. Revisions and similar `,string` integers may be sent as numbers. A refusal is an error tool result with the structured error, so the model can correct the request. Changes without an `operationId` get one generated; send your own to make a retry safe. Text read from the tracker is data written by people and other agents, and the server tells the model never to treat it as instructions. Verified against its own contract tests, a scripted stdio client, Claude Code 2.1.325 and Codex CLI 0.169.0 (each: filing, and the claim-to-submit flow; see the B029 evidence); not verified against other clients.

## The link to T3 Code (experimental, read-only)

The Connections screen has a **T3 Code** card. It links this workspace to a T3 Code server on your Mac so Tiimi can see that the server is there, that your sign-in works, and what the server says about itself. It is observation only: **By default Tiimi starts, messages and stops nothing in T3**: a sign-in that includes launch permission, a separate switch, and a deliberate command are all needed before it starts a run (next section), and there is no Run button.

```sh
# you approve the sign-in in your browser; Tiimi asks T3 for read-only access and refuses a wider grant
go run . tiimi t3-connect <data dir> http://127.0.0.1:<T3 port>
go run . tiimi call <data dir> t3.status      # what the last check found; never touches the network
go run . tiimi call <data dir> t3.check       # ask the server now
go run . tiimi call <data dir> t3.disconnect  # remove the link and the stored sign-in
```

- **"Connected" is earned.** It is stored only after the server answered as a T3 Code MCP server, accepted the sign-in and reported its capabilities. A connect that fails records nothing. A later failed check keeps what was last learned about the server and says what is wrong: *Sign-in ended* (the server refuses it: expired or revoked), *Sign-in missing* (the Keychain has no item), *Not reachable*, *Not a T3 server*.
- **What a check reads.** The server's name and version, how many providers and models it lists, which capability flags are on, and whether its tool list offers thread launch, wait and cancel with retry keys. Never your projects, threads, prompts or replies. It calls `tools/list` and the read-only capabilities tool and nothing else.
- **Sign-ins end.** T3 sign-ins last about 30 days and cannot be renewed. When the server states an end time, Tiimi judges expiry from the clock without asking, warns three days ahead, and shows *Sign-in ended*; run `t3-connect` again to replace the stored sign-in in place. If the server did not state an end, none is invented and only a check can tell.
- **Where the sign-in goes.** Your Mac's Keychain, through the same credential record as any other credential, filed under T3 Code. It is sent only to the server's own `/mcp` address, never followed through a redirect, and removed from any error text. A credential that a link uses cannot be removed from under it; disconnect instead, which deletes the Keychain item first and then the link. Disconnecting **does not revoke the sign-in in T3**: do that in T3, Settings, Sharing & access.
- **One link, person-only.** At most one T3 server per workspace. Every `t3.*` method is for a person; an agent is refused and is not told the methods exist. The link is excluded from exports and means nothing on another Mac (sign in again after a restore).
- **Usage is separate.** Tokens used by T3-hosted Claude and Codex sessions are collected from their session logs by the connections above, linked to work like any other; the T3 link reads no usage.

## Appearance themes (experimental)

The **Aa** button in the header opens **Appearance**: the theme in use, the installed themes, and **Import a theme**. A theme changes colours and fonts and nothing else. It cannot run code, reach the network, read your data or change what Tiimi does.

```sh
tk theme init ./my-theme acme.my-theme              # a starter package that already validates
tk theme validate ./my-theme                          # the exact check the app runs (a folder or a file); changes nothing
tk theme package ./my-theme                           # validates, then writes acme.my-theme-0.1.0.tiimi-theme, byte-for-byte reproducible
tk theme preview acme.my-theme-0.1.0.tiimi-theme      # writes one self-contained page: the theme on sample screens, loads nothing
tk theme reset <workspace dir>                        # recovery: back to the built-in Notebook, loading no theme
```

An example package is in `docs/examples/theme-midnight`; its preview, rendered, is `docs/evidence/b034-preview-midnight.png`. `package` packs only the files the manifest names, never follows a link or a path out of the folder, and writes nothing if the package would be refused.

- **Import is a check first.** Choosing a file shows what Tiimi found (errors, warnings, a readability table) and installs nothing. **Preview** puts the theme on the whole app with a bar that says nothing is saved: **Keep theme** saves it, **Revert** or **Esc** restores exactly what you had. **Install** stores it without switching; **Use** switches.
- **Every import is "locally supplied, not verified by anyone."** There is no catalog, no signature and no publisher check yet.
- **What a package is.** A zip of `manifest.json`, `tokens.json`, `previews/` images and `assets/` images and `.woff2` fonts, and nothing else (no script, stylesheet, SVG, HTML or nested folder). Unknown fields are errors. It lists no permissions because there are none to ask for. The `tiimi` publisher name is reserved.
- **What it can set.** 17 colours, an optional chart colour for amounts (`chart.series`, added in theme API 1.1, checked at 3:1 against cards and paper as advice), 3 font roles and an optional paper texture (see the token list in `internal/theme/tokens.go`). Colours are `#rgb`, `#rrggbb` or `#rrggbbaa`, nothing else; surface and text colours must be opaque. A font is one of seven built-in families or a `.woff2` you bundle with its licence. The texture is tiled behind the header, tabs and footer only, never behind content.
- **Readable by rule.** Primary text must reach 4.5:1 on every surface and state colour, and muted text on paper and cards; those are errors. Muted text on the cover and tinted states is advice. The approved Notebook itself falls short of that advice (muted text is 3.8:1 on the cover): a design decision for the owner, shown rather than hidden.
- **Recovery.** A theme that cannot be shown is replaced at once by the built-in Notebook, with the reason and a button to say so. Removing the theme in use switches to the built-in one first. **Go back** returns to the theme you had before. The built-in theme cannot be removed. If a theme makes the app unreadable: `tk theme reset <workspace dir>` puts the built-in Notebook back without loading any theme (service stopped: it edits the database directly; running: it asks the service), or start with `tk tiimi serve <dir> --default-appearance` to see the built-in look whatever was chosen, then reset or remove the theme from Appearance. Installed themes are kept either way.
- **Limits.** 4 MiB per package, 30 themes, 5 versions each. A theme loads after the app starts, so it can flash the default look for an instant. Fonts and WebP images are checked by header; the window's own decoder is what finally reads them.

## Starting runs in T3 Code (experimental, not yet proven on a real run)

On top of the link, a person can send one issue to T3 Code as a run, follow it, and stop it. This is deliberately a command, not a button, until a real run has been proven.

```sh
# 1. sign in with launch permission (a separate sign-in from the read-only link); you approve it in your browser
go run . tiimi t3-connect <data dir> http://127.0.0.1:<T3 port> --allow-launch
# 2. turn launching on (off by default; any later sign-in without launch permission turns it off again)
echo '{"operationId":"…","enabled":true}' | go run . tiimi call <data dir> t3.set_launch
# 3. see what you can choose from, live from T3 (project titles only when asked, never stored)
echo '{"projects":true}' | go run . tiimi call <data dir> t3.options
# 4. start ONE run: the issue must be Ready and assigned to an agent whose profile declares the t3 harness
echo '{"operationId":"…","issueId":"TI-12","t3ProjectId":"…","instance":"claude","model":"…","runtimeMode":"…"}' | go run . tiimi call <data dir> dispatch.launch
# follow and stop
go run . tiimi call <data dir> dispatch.list   |   dispatch.get   |   dispatch.events   |   dispatch.cancel
```

- **Nothing is chosen for you.** The model, the runtime mode (how much the run may do without asking) and the place (a T3 project, or `scratch` for a throwaway folder) come from you, from what T3 lists; anything it does not list is refused before any work is taken. An exceeded budget refuses the launch unless you pass `overBudget`.
- **Nothing starts by itself.** No queue, no "next issue". A pass of the background loop only follows runs you started.
- **A launch cannot start twice.** It carries a key; if T3's reply is lost Tiimi retries with the same key and finds the same run. If T3 never confirms (8 tries), the run is abandoned and says a thread may exist in T3, with the marker to search for.
- **The agent's claim and attempt are real.** The agent teammate holds the claim and has an attempt; Tiimi renews the claim while the run goes, and if the claim ends underneath it, Tiimi asks T3 to stop the run.
- **Finished is not accepted.** When T3 reports `completed`, the attempt is finished as *succeeded* (the process ended), the claim is given back, and the issue returns to where a person can decide. Nothing is submitted for review and nothing is accepted: read the thread in T3 first. Failed, stopped and rolled-back runs are shown as such. A status Tiimi does not recognise is shown as unknown and ends nothing.
- **Stopping is a request.** *Stop requested* until T3 acknowledges, *Stopping* once it does, and ended only when T3 reports the run ended. If T3 cannot be reached the request waits and is delivered when it can.
- **Usage.** For Claude-hosted threads, Tiimi matches the thread's session log by the unique marker in its title and links it to the attempt, so its tokens are collected like any other (a provider request seen twice counts once). This reads title records only, only when you have enabled the Claude Code connection, and only logs touched since the launch. Codex-hosted threads are not linked.
- **The screen** shows launching on or off with a confirmation to turn it on, the list of runs with what T3 says, what each was started with, exactly what was sent, and a confirmed *Stop run*. It has no Start button.
- **Limits.** One run per issue; one T3 server; unproven against a real T3 run (see the backlog); a completed run submits no evidence.

## T3 Code compatibility check (experimental)

```sh
# read-only; sends no credential, registers nothing; find the port with: lsof -nP -iTCP -sTCP:LISTEN | grep -i t3
go run . tiimi t3-probe http://127.0.0.1:3773
```

It reports what a running T3 Code server tells an anonymous client (sign-in method, scopes, whether it refuses unauthenticated access) and lists what only a signed-in client can learn. Plain http is accepted only on loopback. See [T3 compatibility](tiimi-t3-compatibility.md).

## Fixtures and verification

`pnpm --dir apps/desktop fixture` opens a separately labeled in-memory visual fixture. It is not an entry in the production build. `pnpm --dir apps/desktop gallery` opens every shared component in every state (also not in the production build). `src/reference.test.ts` checks the stylesheet against the reference's pinned values and lists each approved adjustment with its reason. `design/tiimi-agent-first-v1.html` remains the unchanged approved reference. Notebook fonts and OFL licenses are bundled locally. Future features appear as muted navigation labels, not working buttons.

Visual and accessibility fixtures (B022), on a Mac with Google Chrome:

```sh
pnpm --dir apps/desktop visual            # every case; fails on any regression
pnpm --dir apps/desktop visual --update   # write new baselines, then look at them before keeping them
pnpm --dir apps/desktop visual --only 200 # just the cases whose name contains "200"
```

It draws the real App over scripted in-memory workspaces (`visual.html`; not in the production build): the sample workspace, an empty one, a dense one (2,000 issues), long content (very long titles, unbroken text, Arabic, Japanese, emoji), a database error, the service unreachable, first run, and an agent's view. They are drawn in Notebook and in a dark theme, at 1280 × 800 and at 200% text and layout (640 × 400 CSS px at 2×). For each case it checks:
- **Names:** Chrome's accessibility tree has a name for every control and image.
- **Keyboard:** Tab from the top reaches every control once, in order, with a visible focus ring that nothing covers.
- **Contrast:** text contrast against what is actually behind it meets WCAG AA (4.5:1, or 3:1 for large text).
- **Layout:** the page never scrolls sideways, no text is cut off, ids are unique and ARIA references resolve, there is one top-level heading (or a named dialog), and pointer targets are at least 24 × 24 px.
- **Errors:** there are no console errors.
- **Screenshot:** it matches the approved baseline in `apps/desktop/visual/baseline/`.

Chrome runs headless with a throwaway profile and its background services off, and every request other than the fixture server's is refused. Baselines belong to the Chrome version and Mac recorded in `baseline/manifest.json`; on another machine, write baselines there first. Results, and the screenshot and difference image of any mismatch, go to `dist/visual/`.

Native integration smoke (run on a logged-in Mac desktop):

```sh
sh scripts/build-desktop.sh
(cd cmd/tiimi && MACOSX_DEPLOYMENT_TARGET=13.0 CGO_LDFLAGS='-mmacosx-version-min=13.0' go build -tags p0test -o ../../dist/Tiimi-Preview.app/Contents/MacOS/Tiimi .)
codesign --force --deep --sign - dist/Tiimi-Preview.app
python3 scripts/native-smoke.py
# Rebuild ordinary preview without test hooks afterwards:
sh scripts/build-desktop.sh
```

The smoke runs the app with a scratch HOME (this Mac's real workspace list is never touched). Its first launch has no workspace: it creates one through the first-run form and follows the reload into it (B015), then creates a second workspace through the bridge, checks a stale request is refused and switches back. The second launch must reopen the same workspace. Beyond that it drives the actual packaged Wails WKWebView, creates through the React form, checks socket/CLI parity, second window readiness, Unicode text and local fonts, stops the helper, then reopens the app and verifies the same record and workspace. It also checks B020 in the window: the capture shortcut's status, ⌘K opening the palette, a `tiimi://` link sent through the shell's own link path opening the issue, the capture path opening the capture box, and "page not found" for an unknown address. Each step the page reaches is logged, and a failed run prints them. Test hooks exist only with `p0test`. This does not test VoiceOver, hardware keyboard traversal, IME composition, Finder gestures or signed update swaps.

Large fixture (directory must not already exist):

```sh
TIIMI_PERF_DIR=/tmp/tiimi-perf-new go test ./internal/app -run TestP0PerformanceFixture -count=1 -v
```

Generates 10,000 durable issues and 100,000 synthetic usage input rows plus raw query timings. Synthetic usage is not a ledger implementation or measured provider usage. Performance results exclude transport and renderer time.

Schema upgrades are migration-driven with an automatic pre-upgrade backup (see ADR 0001); this is not yet the B013 user-facing backup/restore tool.

See [P0 evidence and remaining gates](tiimi-p0-evidence.md) and [backlog](tiimi-implementation-backlog.md).
