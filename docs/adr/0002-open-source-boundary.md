# ADR 0002 — Open-source local app, non-open-source hosted teams

18 November 2026. Product decision from the owner; the repository layout consequences below are the engineering reading of it and are reversible until B053.

## Decision

- **Open source (this repository, MIT direction):** the local Mac app, local SQLite authority, CLI/MCP, the shared domain/policy code, the `TiimiClient` contract, the sync/change-feed **client protocol**, theme schema/compiler and author tooling. Everything required to use Tiimi locally, and to connect to a hosted workspace, must build and work from this repository without any paid or private component.
- **Not open source:** the hosted teams service (authenticated multi-tenant API, PostgreSQL/Supabase integration, memberships/invitations enforcement, billing/entitlements, hosted operations). It lives in a separate private repository.
- Publication of the open-source repository is a later, separately authorized step. Nothing here has been pushed.

## Consequences

1. **No hosted-only code in this repository.** B053–B061 (hosted API, auth, membership, shared claims, billing boundary) are planned for the private repo. The desktop side of auth/sync (B054 client, B057 client half) stays here, and must not embed service credentials.
2. **Shared policy must be importable from outside this module.** Go forbids importing `internal/` packages from another module. The plan requires the hosted service to run the *same* readiness, claim-fencing, query and validation rules as local (B053, B056). Today `internal/app`, `internal/domain` and `internal/storage` are unexported by Go's rules. Before B053 the policy/domain packages the hosted service must reuse get a public import path (for example `pkg/…` or a small public module); hosted and local then depend on the same code instead of a fork. Until then `internal/` is correct and nothing needs to move. When B011/B012 add readiness and claim rules, write them as pure, storage-independent functions so this move is mechanical.
3. **Dialect conformance, not shared SQL.** Local SQLite and hosted PostgreSQL implement the same storage interface; conformance tests live in the open repository so hosted can run them.
4. **Licensing hygiene:** dependencies in this repository must be compatible with an open-source release (MIT direction). Review third-party notices at B052. Marketplace/theme registry operation (B044/B046) is a separate decision from this boundary.
5. **Local data stays local:** a user without a hosted account keeps full functionality; hosted failures or billing never remove local data (build plan F25).

## Open questions (not decided here)

- Public package path/module name for the shared domain code.
- Whether the theme marketplace registry service is open or hosted-private.
- Contributor license terms for the open repository.

## Note: external imports (B049)

Importing from GitHub or Linear is local and open: it reads files a person saved and never calls the tracker or holds its credentials. Live sync with an external tracker, which would need credentials and a service, is not part of this decision and is not built. Jira and Paperclip stay with the existing `tk` command line (Product 1).
