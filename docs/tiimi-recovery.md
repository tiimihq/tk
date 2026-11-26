# Tiimi data safety: backups, restore, export and recovery

18 November 2026. This describes what is implemented in the foundation preview (B013). There is no backup or restore screen yet; everything below is a command. The preview is not yet a supported place for irreplaceable work.

## What is protected, and where it lives

A workspace is one directory (for example `~/Library/Application Support/Tiimi-P0`) holding `workspace.db`. Backups, exports and imported originals sit beside it:

| Path | Contents | Pruned automatically? |
|---|---|---|
| `backups/workspace-auto-*.db` (+ `.json`) | Scheduled backups | Yes, newest 7 kept |
| `backups/workspace-manual-*.db` | Backups you asked for | Never |
| `backups/workspace-pre-v*.db` | Taken before a schema upgrade | Never |
| `backups/workspace-pre-restore-*.db` | The data a restore replaced | Never |
| `backups/replaced-*/` | The original files a restore moved aside | Never |
| `exports/` | Portable JSON and CSV exports | Never |
| `imports/` | Byte-for-byte originals of imported tk files | Never |

Nothing is ever deleted except old scheduled backups. Back up the whole directory (Time Machine, for instance) for protection against losing the disk: backups beside the database do not help if the disk is lost.

Agent credentials are stored as hashes only, so a backup holds hashes, never usable tokens, and is owner-only. **Restoring a backup revokes every agent credential** (a backup would otherwise silently un-revoke one that was revoked after it was taken); issue agents new credentials afterwards. Exports exclude credentials entirely.

Not included in `workspace.db`, and therefore not in a backup: your existing tk data in `~/.tk` (it has its own files), credentials held in the macOS Keychain, installed themes (not built yet), and attachments (not built yet; they will be included when they exist).

## Backups

```sh
tk tiimi backup  <dir>     # take a verified backup now (the service must be running)
tk tiimi backups <dir>     # list them, newest first
```

The service also takes a scheduled backup at start and then daily, but only when something changed since the last one and the workspace is not empty.

A backup is a transactionally consistent snapshot taken while the service keeps working, through a separate read-only connection. Each backup is checked straight away (structural integrity, foreign keys, the migration ledger, a SHA-256 recorded in a `.json` manifest). A backup that fails its check is deleted, never left looking valid. Verify an older backup with `tk tiimi call <dir> backup.verify` and `{"id":"<id>"}`.

**Trust levels.** `checksumVerified` means the file matches the checksum recorded when it was made. A file without a manifest (for example one copied from elsewhere) is only checked structurally; SQLite cannot detect a changed data byte inside a page by itself. Prefer backups Tiimi made.

## Restoring

Restore is a deliberate, offline operation: the service must be stopped, so nothing is writing to the database being replaced.

```sh
tk tiimi restore <dir> <backup id or absolute path>            # preview only
tk tiimi stop <dir>
tk tiimi restore <dir> <backup id or absolute path> --apply    # do it
```

The preview shows the backup's counts against the current data, how many issues were created and how many edited since the backup (that is what you would lose), whether it belongs to the same workspace, and whether it will be upgraded.

Applying does this, in order, and stops at the first problem without touching your data:

1. Inspects the backup (structure, foreign keys, migration ledger, manifest checksum). A damaged or edited backup is refused.
2. Saves a verified safety copy of the current data as a `pre-restore` backup.
3. Builds the replacement away from the live files: copies the backup, upgrades it to this version if it is older, rotates the change-feed epoch and ends any active claims, then checks it again.
4. Moves the old files to `backups/replaced-*/` and puts the replacement in place with an atomic rename.

A crash at any point leaves either your old data or a complete replacement; the next start finishes or cancels the restore, so you never face a silently empty workspace.

**Restoring rewinds time.** Work done after the backup is not in the restored data. Claims that were active when the backup was taken are ended (their issues return to Ready or Triage) and workers must claim again. Connected clients are told to reload. Operations a client was told succeeded after the backup was taken are gone, and a client that retries one will repeat it. Restore is undoable: restore the `pre-restore` backup the same way.

### Restoring onto a new Mac

Install Tiimi, start it once (this creates an empty workspace), stop it, and run `tk tiimi restore <dir> /absolute/path/to/backup.db --apply`. The restored workspace takes the backup's identity. Copy the backup file together with its `.json` manifest if you want the checksum verified.

## If a backup or database is from a newer Tiimi

Tiimi refuses to open or restore a database whose schema is newer than it understands, and says so, rather than risk damaging it:

- Your current data is not changed by the refusal.
- Install a Tiimi version that supports that schema (the message names the number) and use it to open or restore the file.
- Do not edit the file or point an older tk at it. Older tk keeps its own `~/.tk` files and is unaffected.
- There are no down-migrations. To go back to an older Tiimi, restore a backup made by that version.

## Export

```sh
tk tiimi export <dir>
```

Writes `exports/tiimi-export-*.json` (the whole workspace: issues, comments, links, claims, history, actors, imported legacy records) and an issues CSV, both owner-only. The JSON is lossless; the CSV prefixes a cell starting with `= + - @` with an apostrophe so a spreadsheet cannot run it.

Exports are built from an explicit list of tables. Left out on purpose: operation receipts, the database generation id, schema bookkeeping and the search index, and machine-specific file paths. A table that nobody classified stops the export instead of being exported, so credentials added in future cannot leak by default. Importing a Tiimi export back is not built yet.

## Known limits

- No backup screen, schedule settings or restore UI yet (B015/B019 and the data settings work).
- Restore cannot run while the service is running; the desktop shell will stop and restart it for you when the screen exists.
- Backups live on the same disk as the database unless you copy them elsewhere.
- Attachments, themes and credentials are not in `workspace.db` (see above).
- Backups and exports are not encrypted.
