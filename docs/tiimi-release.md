# Releasing and updating the Tiimi desktop app

How a Tiimi release is built, signed and delivered, how the app updates itself, and what is still untested. Nothing here publishes anything: building produces two files, and putting them on a server is a separate, deliberate step.

## What a release is

Two files per channel and version:

- `Tiimi-<channel>-<version>.zip`: the `.app` (the window `Tiimi` and the per-workspace `tk-service`, one universal binary each).
- `<channel>.json`: the **update manifest** (Wails update-manifest schema 1) naming that zip, with its SHA-256 digest and an Ed25519 signature of the digest, written by `tiimi-release sign`.

Two channels exist, each with its own app identity, so one can never install the other:

| Channel | App name | Bundle ID |
|---|---|---|
| `stable` | Tiimi | `dev.tiimi.app` |
| `preview` | Tiimi Preview | `dev.tiimi.preview` |

A local build (`scripts/build-desktop.sh`) is version `dev`, bundle ID `dev.tiimi.p0`, and **never updates itself**: the Updates screen says so.

## Building one

```sh
# once, kept outside the repository (chmod 600, never printed, never committed):
go run ./cmd/tiimi-release keygen ~/.tiimi-update.key

VERSION=1.2.3 CHANNEL=stable \
FEED=https://updates.example.org/stable.json \
UPDATE_KEY_FILE=~/.tiimi-update.key \
SIGN_IDENTITY="Developer ID Application: … (TEAMID)" TEAM_ID=TEAMID \
NOTARY_PROFILE=tiimi-notary \
sh scripts/release-desktop.sh
```

`scripts/release-desktop.sh` builds the frontend, builds both programs for arm64 and amd64 and joins them with `lipo`, writes `Info.plist`, signs inside out with the hardened runtime, notarizes and staples when `NOTARY_PROFILE` is set, checks the finished app (`tiimi-release check`), zips it with `ditto` (no `._` metadata files: the updater unpacks those as ordinary files and they break the signature's seal, and the script fails if any are present), and signs the manifest. The `FEED` must be `https` and is stamped into the app along with the public update key and the Developer team. With no `SIGN_IDENTITY` the app is ad-hoc signed, which runs only on the Mac that built it: that is for testing, and the script says so.

Upload the zip, then the manifest (the manifest is what makes a release visible; publish it last).

## How the app updates itself

- **Check:** once a day (the first check about a minute after launch), or when the person presses CHECK NOW in Settings → This Mac → Updates. The request carries only Tiimi's version, the channel, `darwin` and the processor type. Nothing from any workspace. It can be turned off in the same screen. Development builds never contact the feed.
- **Find:** a found update is shown in a notice and on the Updates screen with its release notes (plain text, as written). Nothing downloads or installs without the person.
- **Download:** DOWNLOAD AND INSTALL downloads to a staging folder next to the app and verifies it. Nothing on disk that runs changes yet. Verification, all required: the archive's digest and Ed25519 signature against the **public key built into the app** (missing or wrong signatures are refused; there is no unsigned path), then that the unpacked app is this channel's app (`CFBundleIdentifier` equals the running app's), is the version the manifest offered, carries both `Tiimi` and `tk-service`, has no stray metadata files, and passes `codesign --verify --deep --strict` (and, when the build names a Developer team, is signed by that team). The signature covers only the archive's bytes, so the bundle checks are what stop a validly signed older build, or the other channel's build, being served in its place.
- **Install:** RESTART TO UPDATE only works for an update that passed the checks above. A helper process waits for the app to quit, moves the old app to `<app>.bak`, moves the new one in, validates it with `codesign`, and opens it. If the swap, the validation or the launch fails, the old app is put back.
- **Helper coordination:** the new app replaces any workspace service left running from the old release (it asks it to shut down, waits for it, and starts its own) when a workspace opens. Data is untouched; the database migrates forward with the usual automatic pre-upgrade backup.
- **Where it cannot run:** from a disk image, from a read-only or translocated location, or where the person cannot write the app's folder. The Updates screen says to move Tiimi to Applications.

## Rollback

- A failed update restores the previous app automatically (above).
- A release found to be bad after it installed is **fixed by publishing a newer one**. Tiimi does not offer an older version as an update.
- To go back by hand: install an older release over the app, and restore the workspace's automatic pre-migration backup (`tk tiimi restore <workspace> <backup-id> --apply`; see [data safety](tiimi-recovery.md)). An older binary refuses a newer database, and it should: restoring is a deliberate choice that loses what was done since the upgrade.
- To stop a bad release from spreading: remove or replace the channel's manifest.

## What was and was not tested

Tested on the reference Mac with no network and nothing published (`scripts/update-smoke.py`): builds three versions of a test-only app (its own bundle ID, `dev.tiimi.smoke`, no `tiimi://` links, and a data folder built in so it never touches the real Tiimi folders), serves the signed feed from `127.0.0.1`, runs 1.0.0 from a scratch Applications folder, and checks that it detects 1.1.0, downloads and verifies it, restarts through the real Wails updater, that macOS relaunches the swapped app, that the new app replaced the old workspace service, that no `.bak` is left, and that a 1.2.0 whose zip was changed after signing is refused ("digest mismatch") and leaves 1.1.0 as it was. Unit tests cover tampered, unsigned, wrong-key, other-channel, older-relabelled and metadata-bearing downloads, each refused for its own reason.

**Not tested, and needed before a public release:**

- Developer ID signing, notarization and stapling (the smoke is ad-hoc signed; the Team ID requirement is covered by a test of the check's arguments only, not against a real certificate).
- Gatekeeper's first-launch checks of a downloaded, quarantined build; the app updating while a window has unsaved text (drafts are saved as they are typed, but this was not run).
- An Intel Mac, and a universal build running on one.
- A real host and TLS for the feed, caching, and a feed that is down or slow in the field.
- A macOS CI workflow. None exists; the CLI release workflow is separate.
- Anything on a Mac other than the reference machine.

## What a person has to provide

An Apple Developer ID certificate and its Team ID, a `notarytool` keychain profile, the update signing key (made once with `keygen`; losing it means shipping a new key inside a new release by hand), and a place to host the two files over https.
