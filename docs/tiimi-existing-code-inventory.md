# B001 — existing code and storage inventory

Inspected 18 November 2026, before changes. Git status was clean. No applicable AGENTS.md was present in the workspace or ancestor directories. Repository baseline: `01ee70c767903a128ae77d40b8701fa73b085714`.

| Area | Existing implementation / compatibility obligation |
|---|---|
| CLI | Root `main.go`, `go build .`; preserve new/edit/list/show/start/note/handoff/done/receipt/setup/login/daemon behavior |
| Adapters | `backend.go` interface and local, GitHub, Linear, Jira, Paperclip implementations; existing package-main regression tests |
| Terminal board | `internal/board`, `board_store.go`; an adapter, not an independent durable database |
| Local issues | `backend_local.go`: `~/.tk/local/store.json`, `store.lock`, temp+rename writes; prefix/counter/agent, issues, comments, embedded raw cost events |
| Session state | `session.go`: `session.json` legacy; `sessions/*.json` per-folder active state; `closed/*.json`; preserve external run/session IDs and boundaries |
| Cost observations | `cost_store.go`: `costs/<KEY>.json`; `ledger.go`: `ledger/<runID>.json` posted/pending batches; preserve dedupe keys and raw pricing provenance |
| Retry work | `outbox.go`: `outbox/*.json`, `outbox/failed`, `outbox.lock`; never silently drop pending writes |
| Read cache | `cache.go`: `cache/*.json`; disposable, not authority |
| Configuration/secrets | `~/.tk/config.json`, OS secret store through `secrets.go`, legacy token files and opt-in file fallback; exclude credentials from future exports |
| Daemon | `daemon.go` collector/status (`daemon.json`); `service.go` launchd and `service_systemd.go`; `logs/tkd.log`; currently no workspace command API |
| Builds/releases | `.github/workflows/ci.yml`: Go vet/tests/race and six OS/architecture CGo-free root builds; `.goreleaser.yaml` root binary, signing/notarization and draft release; preserve them |
| External companion repos | Parent `tk-plugin/`, `tkd-adapter/` are outside this repository and untouched |

Baseline `go test ./...` passed. No live store or credential contents were read for the inventory. Future B008 must reconcile issues, comments, active/closed sessions, ledgers and outbox before any authority switch. A JSON backup alone is not a complete migration if external observations or queued writes disappear.

Approved docs live under `docs/`; frozen design lives under `design/`. They were copied deliberately rather than moving/deleting the workspace originals. Historical source references such as `tk/session.go` in those research documents refer to the original workspace layout.

**Update 18 November (B006):** the `~/.tk` home resolution, file lock, `local/store.json` and `costs/*.json` logic moved from `package main` into `internal/tkstore`; behavior and formats are unchanged (see the backlog for the verification). The table above describes the original locations of everything else.
