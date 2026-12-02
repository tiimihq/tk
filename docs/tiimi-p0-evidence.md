# Tiimi P0 evidence and remaining gates

18 November 2026. This records what was observed on one machine. It is evidence for a provisional stack decision, not a pass of the P0 exit gate.

## Reference environment

Apple M1, 8 GB RAM, macOS 27.0.1 (26A434), Go 1.27.3, Node 25.2.0, pnpm 10.10.0, Wails 3.1.0. Raw files are in [`evidence/`](evidence/). Intel was not tested.

## What was observed

| Gate item | Observation | Evidence |
|---|---|---|
| Pinned build from clean checkout | `sh scripts/build-desktop.sh` builds the frontend, `tk-service` and the CGo shell into `dist/Tiimi-Preview.app`; `codesign --verify --deep --strict` reports valid on disk after the build finishes | build log, command output |
| Launch via LaunchServices | `open -n dist/Tiimi-Preview.app --args --workspace <dir>` produced an on-screen window owned by the app (1099×819) and started the `tk-service` helper | window list + process list |
| Packaged renderer and bridge | Native smoke drives the real WKWebView: create through the React form, socket/CLI parity, second-window runtime ready, Unicode (`café 日本語`), bundled fonts loaded | [`p0-native-smoke.json`](evidence/p0-native-smoke.json) |
| Helper loss and recovery | From inside the real WKWebView the helper was stopped through the bridge, confirmed gone, and an ordinary call then restarted it: new instance ID, same workspace, same data, in both smoke phases | [`p0-native-smoke.json`](evidence/p0-native-smoke.json) `recoveredAfterStop` |
| Persistence across helper restart | Smoke stops the helper, reopens, and finds the same issue by ID | same file, phase `reopen-after-helper-restart` |
| Second instance | A second `open -n` launched; the helper kept answering `hello` with the same workspace and actor. A single helper process after the second launch was **not** asserted; competing-writer rejection is covered by Go lock tests | terminal output; `internal/localapi` tests |
| Keychain | An isolated generic-password item round-tripped through the `security` tool and was deleted. This proves the OS service is available, **not** that Tiimi code stores or reads secrets | command output |
| Query latency | 10,000 durable issues, 100 searches: p95 23.2 ms in the Go service (budget 200 ms). 100,000 synthetic usage rows were generated; they are not a ledger. Excludes transport and renderer | [`p0-query-performance.json`](evidence/p0-query-performance.json) |
| Updater library | Upstream Wails updater tests for fail-closed verification pass. Tiimi now uses the updater (B050; see [releasing and updating](tiimi-release.md)): signing key pinned, fail-closed, with a real two-version swap on the reference Mac (`scripts/update-smoke.py`, ad-hoc signed, local feed) | [`p0-upstream-updater-tests.txt`](evidence/p0-upstream-updater-tests.txt) |
| Go checks | `go build ./...`, `go vet ./...`, `go test -race ./...` pass at the time of writing; CGo-free builds for windows/amd64, linux/arm64, darwin/arm64 compile | local run |

## Not verified (still open)

- Sleep/wake recovery of the helper and window. (Recovery after the helper *stops* is now verified natively; recovery after the machine sleeps is not.)
- Developer ID signing and notarization of an update, and a swap on a second Mac or an Intel Mac. (The two-version swap, tampered-download rejection and coordinated app + helper update were run with ad-hoc signing; see B050.) The bundle is ad-hoc signed only.
- VoiceOver, hardware keyboard traversal, IME composition, text scaling, Finder gestures (Dock/double-click launch), drag and drop.
- Cold-launch time, idle CPU/wakeups and battery. Only query time was measured.
- Intel build.
- Keychain access from Tiimi's own code (no Tiimi feature stores a secret yet).
- Browser-driven tests are not desktop end-to-end coverage; the native smoke is the only packaged-app automation and is integration-level, not accessibility.

## Decision

Wails v3 remains **provisional**. Nothing observed contradicts it, but sleep/wake, signed update and accessibility are the gates most likely to expose a platform problem, and they have not run. Do not record a Tauri comparison as a failure; none was attempted. Re-evaluate when those gates are run, before B050 packaging work depends on them.
