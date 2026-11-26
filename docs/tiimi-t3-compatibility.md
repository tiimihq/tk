# T3 Code compatibility spike (B047)

Run on 2026-11-19 against **T3 Code (Beta) 0.1.9** as installed on this Mac. This is evidence, not a connector. (Since 2026-11-24 a read-only **link** exists, see "What was built from this" at the end; it observes the server and launches nothing.) Every claim below says how it is known, and anything not proven says so.

## Verdict

- **Stage 1, credential-free: done.** The installed 0.1.9 offers a standard sign-in for outside clients (OAuth authorization-code with PKCE, public client, person-approved, scopes `orchestration:read` and `orchestration:operate`). That is the supported way for Tiimi to connect; no session credential has to be borrowed, and none was.
- **Stage 2a, read-only sign-in: done (2026-11-19).** A person approved a Read only sign-in and `tk tiimi t3-signin` read the real tool list, capabilities and project listing. See "Proven with a read-only sign-in".
- **Stage 2b, launch, cancel, recovery: done (2026-11-19).** A person approved a Supervised-level sign-in; one cheap scratch run was launched, retried, waited on, cancelled and read back. See "Proven with a launch test".
- **B047 is complete for its acceptance text, with its unknowns listed.** Event replay and reconnect, what a read-only grant gets when it calls a write tool, and Codex-hosted threads were not tested. Nothing here is a connector: no Tiimi code talks to T3 yet. The credential storage a connector needs (B024) was built after this report; the connector was not.

## How the evidence was gathered (and what was deliberately not touched)

| Source | What it gave | Boundary kept |
|---|---|---|
| T3's published documentation (`docs/orchestration-v2`, `docs/user/outside-agents.md`, `docs/internals/environment-auth.md`, `main`) | The intended model | Documentation is not the installed version; every use is labelled |
| Installed CLI `t3 --version`, `t3 --help`, `t3 auth --help` | Version and command surface | Help only; no command that changes state |
| `tk tiimi t3-probe http://127.0.0.1:<port>` (new, `internal/t3probe`) | What the running server tells an anonymous client | Anonymous `GET`s only; no credential; registers nothing; follows no redirect; 64 KB cap; loopback http or https only |
| The app bundle's own server code, read as text from a scratch copy | Tool names, schemas, descriptions on 0.1.9 | Never executed; T3's user data (`~/.t3/userdata`, which holds its credentials and conversations) was never read |
| Standard Claude Code and Codex log folders (counts of field values only) | How T3-hosted sessions look in the provider logs | Counts only; no content |

Not done, on purpose: the MCP tools this assistant itself was given by T3 were **not** used to test T3, because that is another session's credential, which is exactly what the spike must not borrow. No OAuth client was registered, and no thread was launched.

## Proven on the installed 0.1.9

| Claim | Evidence |
|---|---|
| The server listens on loopback and serves an MCP endpoint at `/mcp` | Probe: `GET /mcp` answers |
| An anonymous client is refused in the standard way | Probe: `401`, `WWW-Authenticate: Bearer resource_metadata="…/.well-known/oauth-protected-resource/mcp"`, body `invalid_mcp_credential` |
| Discovery is standard (RFC 9728 / RFC 8414) | Probe: protected-resource and authorization-server documents served |
| Sign-in is authorization-code with **PKCE S256 only**; clients are **public** (no secret); **dynamic registration** is offered; the response carries the issuer | Probe: `code_challenge_methods_supported:["S256"]`, `token_endpoint_auth_methods_supported:["none"]`, `registration_endpoint`, `authorization_response_iss_parameter_supported:true` |
| Scopes are `orchestration:read` and `orchestration:operate` | Probe |
| **No refresh grant is advertised** | Probe: `grant_types_supported:["authorization_code"]`. When a sign-in ends a person must approve again (the docs say a sign-in lasts 30 days; unproven here) |
| The MCP toolkit on 0.1.9 includes thread launch, list, read, send, wait, interrupt, search, update, configure, fork; project list/read/create/update/delete; `delegate_task`, `task_status`, `task_cancel`; `orchestrator_capabilities`; `create_threads`; scheduling; pending requests; environment link; pull-request, preview and device tools | Installed server code |
| **`t3_thread_launch` takes a `clientRequestId`** ("After an error or lost reply, retry with the same `clientRequestId`") and returns `{threadId, link, projectId, modelSelection, runId \| null, status \| null}` | Installed server code |
| **No tool in the toolkit reads usage** | Installed server code (absence; not proof that no other interface does) |
| T3-hosted Claude Code sessions are written to the **standard Claude log folder** and are recognizable: records carry `entrypoint: "t3-code"` | This machine's logs: 2,656 such lines |
| T3-hosted Codex sessions are written to the standard rollout folder, with `originator: "T3 Code"` | This machine's logs: 2 of 68 sessions |

## Proven with a read-only sign-in (2026-11-19, T3 Code 0.1.9)

Evidence: `docs/evidence/b047-readonly-signin-0.1.9.json` (names, shapes and counts only). The sign-in needed a one-time pairing code that the person made with `t3 auth pairing create --scope orchestration:read --ttl 5m` (the default code carries every T3 scope, so it must be narrowed) and pasted into T3's own approval page. T3's "Use T3 Code in another app (MCP)" dialog did not show a code on this version.

| Claim | Evidence |
|---|---|
| The grant was exactly `orchestration:read`; the access token lasts **30 days (2,592,000 s)**; **no refresh token** is issued | Token response |
| MCP protocol `2025-06-18`; server `T3 Code` 0.1.9; a session id is returned in the `Mcp-Session-Id` header | `initialize` |
| A read-only grant is shown **all 68 tools**, including every write tool. The tool list is not scoped to the grant; refusal can only happen at call time, and **what a refused call returns is still unproven** (no write tool was called) | `tools/list` |
| `t3_thread_launch`: inputs `title` (required), `message`, `projectId`, `scratch`, `modelSelection`, `runtimeMode`, `interactionMode`, `workspaceStrategy`, `attachments`, `environmentId`, `clientRequestId`; marked destructive and not idempotent (the retry key is what makes a retry safe) | `tools/list` |
| `t3_thread_wait`: read-only, idempotent; `threadId` required; `runId`, `timeoutMs`, `untilDelegatedWorkSettled` | `tools/list` |
| `t3_thread_interrupt`: destructive; `threadId` required; `runId`, `reason`, `stop`, and a `clientRequestId` (a cancel is retry-safe too) | `tools/list` |
| `t3_thread_read` is **not** read-only and not destructive (reading can mark a result delivered); `t3_thread_list`, `t3_thread_search`, `t3_project_list/read`, `orchestrator_capabilities` are read-only | `tools/list` annotations |
| `orchestrator_capabilities` reports features `cancellation`, `asyncPolling`, `incrementalThreadRead`, `threadManagement`, `scheduledTasks`, `batchThreadCreation`, `appOwnedSubagents`, 10 provider instances each with `canRunChildTask` and a model list, and `parentThreadId: null` (an external client has no parent thread) | Call shape (the feature values were not recorded) |
| `t3_project_list` pages with a numeric `nextCursor`; a project carries an id, title, workspace root, timestamps and default-model/environment fields | Call shape; 20 projects on this machine |
| An external client sees the same tool surface as an agent T3 spawned (`create_threads`, `delegate_task`, `schedule_task`, preview and device tools), so what a grant may actually do is decided by its scope and runtime-mode ceiling, not by what is listed | `tools/list` |

Not recorded in this run, so still unknown: the **values** of the capability features, the provider and model names, the exact identifier formats per field (the tool classified a field by name only, so `id` came back "mixed"), and the enumerations behind `runtimeMode` and `interactionMode`. The tool is being extended to record these before the next sign-in.

## Proven with a launch test (2026-11-19, T3 Code 0.1.9)

Evidence: `docs/evidence/b047-launch-test-0.1.9.json` and `docs/evidence/b047-local-findings.txt`. One thread, in a throwaway scratch folder (no project), on `claude-haiku-5-5`, in runtime mode `approval-required` (the most restrictive of `approval-required`, `auto-accept-edits`, `auto`, `full-access`), under a sign-in the person capped at Supervised. It was interrupted within seconds and consumed no tokens.

| Claim | Evidence |
|---|---|
| **Launch is retry-safe on 0.1.9.** The identical `t3_thread_launch` repeated with the same `clientRequestId` returned the **same thread and run**; no second thread existed | Launch twice; one thread created |
| Launch returns `{threadId, runId, status, link, projectId, modelSelection}` at once, with status `preparing` | Launch result |
| **A wait that times out does not cancel the run.** A 3-second wait returned status `running` and a `timedOut` flag (the docs call it `waitTimedOut`; the field on 0.1.9 is `timedOut`) | Wait result |
| **Interrupt stops the run.** The run reached `interrupted`. Repeating the interrupt with the same `clientRequestId` returned normally, and an interrupt with nothing running returned normally with `runId: null`. The docs say an idle interrupt returns `no_active_run`; on 0.1.9 it is an ordinary result, so a client must read `runId`/`status`, not expect an error | Interrupt results |
| `modelSelection` is `{provider, instanceId, model, options}` with only `model` required; the capabilities call lists the provider instances and model ids to fill it from | Tool schema and capabilities |
| Capabilities report `cancellation`, `asyncPolling`, `incrementalThreadRead`, `threadManagement`, `scheduledTasks`, `batchThreadCreation`, `appOwnedSubagents` all **true**, and `maxBatchThreads` 20; 10 provider instances, among them Claude (4 listed models) and Codex | `orchestrator_capabilities` |
| Identifiers: a project id is a UUID; **thread and run ids are opaque strings of no recognised format** and must not be parsed | Id classification |
| **`t3_thread_read` does not expose the provider's own session id.** It returns the thread (status, run ids, `worktreePath`, `providerInstanceId`, `model`, counts) and its items | Thread read shape |
| **A thread can nevertheless be matched to its session deterministically.** T3 writes the thread **title** into the Claude session log as a `custom-title` record that carries the `sessionId`; our title appeared there exactly. The log file is named for the session id and sits in a folder named for the scratch working directory (`~/.t3/scratch/<date>-<slug>-<8hex>`) | The run's own log |
| **A T3-hosted session's usage is collected once.** On a real T3-hosted session (1,579 usage lines for 680 distinct messages) the ledger recorded 680 events, 0 duplicates, 0 rejected; a second scan added none | Collector run in a throwaway workspace |

### How Tiimi can link a T3 run to its usage (proven for Claude-hosted threads on 0.1.9)

Launch the thread with a **title Tiimi chose and made unique** (for example containing the attempt id). Claude's session log then contains a `custom-title` record with that title and the `sessionId`, and Tiimi binds that session to the attempt (`attempts.attach_session`); the existing collector does the rest, and the ledger already collapses a request seen twice. No prompt or reply text is read. Cautions: T3 can regenerate a thread's title (`titleRegeneration` is a thread field), after which a later `custom-title` may differ, so the first matching record is the one to use; a thread cancelled before the model answers has no usage; this was shown for Claude only, and a Codex-hosted thread's log (`originator: "T3 Code"`) was not tested.

## Documented, not proven on 0.1.9

- A sign-in lasts 30 days; a pairing code works once and expires after 5 minutes; access levels run from **Read only** (reads projects and threads, lists providers and models) to **Full access** (also starts, messages and stops threads); a grant carries a signed runtime-mode ceiling, so a thread an agent starts cannot exceed it. (`outside-agents.md`, `environment-auth.md`, current `main`.)
- Credentials may be sent only over `https` or to `localhost`.
- `t3_thread_wait`: a timeout never cancels the work; `t3_thread_interrupt` returns `no_active_run` when idle; `task_cancel` settles a delegated task as `interrupted`.
- The server replays persisted events and then follows live ones, so finalization survives restarts.
- `t3 thread start|send|show|list` and `t3 auth pairing create` run on the host without a sign-in.

The release notes show 0.1.11 nightlies newer than the installed 0.1.9, so documentation on `main` may describe behaviour 0.1.9 lacks. Treat this list as hypotheses until a signed-in probe confirms each.

## Where the documentation and the installed version disagree

- **Retry key.** The documentation pinned in the research notes says `t3_thread_launch` "has no retry key". The installed 0.1.9 accepts `clientRequestId` **and honours it** (proven: a repeat returned the same thread). A version without it must not be assumed safe.
- **Wait flag and idle interrupt.** The docs name the wait flag `waitTimedOut` (0.1.9: `timedOut`) and say an idle interrupt returns `no_active_run` (0.1.9: an ordinary result with `runId: null`).
- **Read is not read-only.** `t3_thread_read` is not marked read-only on 0.1.9: its description says reading a child's final result marks it delivered. A Tiimi "read" of T3 state can change T3 state; the connector must say so and avoid reading what it does not need.

## Unknowns that remain

Listed by the probe itself (`cannotLearnWithoutSignIn`) so a report can never imply otherwise: the tool list and exact schemas as an external client sees them; identifier formats; **whether a thread exposes the provider's own session id** (needed to link a T3 run to a log, see below); event replay and reconnect for an external client; what a read-only grant can see and what a refused call returns; access-token lifetime and any refresh; rate limits; launch, cancel and recovery behaviour.

## What this means for Tiimi (design consequences, not yet built)

1. **Connection kind `t3-mcp`**, a person-approved OAuth sign-in as a public client with PKCE over loopback redirect. Start with `orchestration:read`; request `orchestration:operate` only when a person chooses a dispatch feature. Needs the Keychain-backed credential storage that B024 has not built, so **no T3 connector can ship before that**.
2. **Dispatch** (later): `t3_thread_launch` with a `clientRequestId` derived from the Tiimi attempt id, so a lost reply is retried rather than duplicated; bind the returned `threadId` and `runId` to the attempt; `t3_thread_wait` to follow it (a timeout is not a failure); `t3_thread_interrupt` to cancel. T3 keeps ownership of the thread, conversation and worktree; Tiimi keeps the claim and the attempt.
3. **Usage needs no T3 interface.** T3-hosted Claude and Codex sessions land in the provider logs Tiimi already collects, and the ledger already collapses the same provider request seen twice by its provider request id, so a T3-hosted session cannot be double counted. T3's own usage page is not read.
4. **Linking a T3 run to its log is the open problem.** Tiimi's collector needs the provider session id. Candidates, none proven: a thread field exposing it (unknown), the `entrypoint`/`originator` marker plus working directory and time window (a heuristic, never to be presented as exact), or a title marker (unverified that T3 writes it to the log). Until one is proven, a person or agent links the session with `attempts.attach_session`, as today.
5. **Nothing more than observation for budgets.** There is no admission or reservation interface in the toolkit; `t3_thread_interrupt` can request a stop of a running turn, which is a cancel, not a spending cap.

## Risks and cautions

- **Open registration.** Dynamic client registration is offered to anyone who can reach the port; the person's approval is the only gate. The sign-in page names the receiving host and the docs warn to approve only sign-ins you just started; Tiimi must make its own approval step equally explicit.
- **Wide CORS.** The server answers its discovery and its 401 with `access-control-allow-origin: *`. Tiimi must not treat a page's ability to reach T3 as trust.
- **Loopback only for credentials.** The docs state sign-in credentials are sent only over https or to localhost; a LAN or Tailscale address over plain http cannot complete a sign-in. The probe refuses plain http off loopback for the same reason.
- **It is a beta, moving fast.** Re-run the probe on every T3 update and compare.

## What is needed to finish B047 (needs a person)

1. ~~A read-only sign-in~~ **Done 2026-11-19.** Remaining from it: refusal behaviour of a write tool under a read-only grant (provable only by calling one), identifier formats per field, enumerations, capability values.
2. **An explicitly chosen test task** for launch, cancel and recovery, at a runtime mode you choose, in a project you choose (it will start a real agent run and spend real tokens). Prove: launch returns ids; a repeated `clientRequestId` does not create a second run; `t3_thread_wait` timeout does not cancel; `t3_thread_interrupt` stops it; the usage appears once in the Tiimi ledger when the session is linked.
3. Revoke the test sign-in in T3 (Settings → Sharing & access) afterwards. (Each run registers its own test client; revoke all of them.)

**Both of the above were done on 2026-11-19.** What remains untested: event replay and reconnect for an external client, what a read-only grant gets when it calls a write tool, Codex-hosted threads, a launched run that completes normally (the one launched was cancelled before it produced tokens), and recovery after T3 restarts mid-run.

Re-run the credential-free part at any time: `tk tiimi t3-probe http://127.0.0.1:<port>` (find the port with `lsof -nP -iTCP -sTCP:LISTEN | grep -i t3`).

## What was built from this (2026-11-24)

A **read-only link**, not a launcher. `tk tiimi t3-connect <dir> <address>` runs the OAuth sign-in this report proved (read scope only; a wider grant is refused and nothing is stored), stores the token in the Keychain through the credential record, and `t3.connect` asks the server before recording anything. A check calls `tools/list` and `orchestrator_capabilities` and records the server version, provider and model counts, capability flags, and whether launch, wait and interrupt are all offered with `clientRequestId` on launch and interrupt (the fact the launch decision above depends on). See the foundation guide for behaviour and the ADR for the rules.

Still true, and still not built: a launch, a cancel or a wait from Tiimi; binding a launched thread to an attempt (the title marker above is the proven route); recovery after T3 restarts; reading T3 at all beyond the capability report. Those are B048 and need a person to choose the first real run. Not proven by this slice, only by the fakes it was tested against: how the link behaves across a real 30-day expiry, and what a revoked sign-in returns from a real server (a 401 is assumed and treated as "ended").

### Statuses and results, from the installed server's code (read 2026-11-24, not executed)

Read as text from the 0.1.9 app bundle: a run's status is one of `preparing, queued, starting, running, waiting, completed, interrupted, failed, cancelled, rolled_back`; a thread's status is `idle` or a run status; a delegated task's is `queued, running, waiting, completed, failed, cancelled, interrupted`. The wait result is `{threadId, runId, status, timedOut, next?, resultRun?}`; an interrupt result's status is `interrupt_requested`, `no_active_run`, or a terminal status. Tiimi's dispatch (B048) uses exactly these and treats anything else as unknown. This is evidence of the interface, not of behaviour: what a real run does on each is unproven.

### B048 (2026-11-24)

Launch, follow, stop and reconcile are built (see the backlog and the foundation guide) against a simulator written from the above. Still unproven on a real server: a normal completion, a stop that lands on a working run, a `waiting` run, T3 restarting mid-run, and Codex-hosted usage linking.
