# Moving your work into Tiimi

How to bring your issues from GitHub Issues or Linear into a Tiimi workspace, what you will see, and what to do afterwards. The same steps appear inside Tiimi under **Settings → Import**.

**The short version:** you save your issues to a file, Tiimi shows you exactly what it would do with it, and only when you confirm does it write anything. Tiimi never connects to GitHub or Linear and never asks for your sign-in; nothing in your tracker is changed or deleted.

| From | Can you move? | How |
|---|---|---|
| GitHub Issues | Yes | Save the list with one `gh` command, then import the file. |
| Linear | Yes | Save the issues with `scripts/linear-export.py`, then import the file. |
| Jira | **No, not yet** | No importer exists. See [Jira](#jira). |
| Paperclip | No | Not importable; the `tk` command line keeps working with it as before. |

## Before you start

- Have a Tiimi workspace open. Importing is for people only; an agent cannot do it.
- Do a first run into a **scratch workspace** if the tracker is large or you are unsure (Workspaces → create one). Importing is safe to repeat and nothing is deleted, but a scratch workspace lets you look first.
- Optional: create a **project** in Tiimi if you want every imported issue to land in one.
- Optional: decide who owns what. Tiimi never creates a person from a name in your tracker; you can map an assignee to a teammate that already exists in Tiimi.

## From GitHub

1. **Install GitHub's command line** (`gh`) and sign in once: `gh auth login`. This is between you and GitHub; Tiimi never sees it.
2. **Save the issues.** Replace `OWNER/REPO` and run:

   ```sh
   gh api "repos/OWNER/REPO/issues?state=all&per_page=100" --paginate --slurp > github-issues.json
   ```

   Two details matter. `state=all` includes closed issues (GitHub returns only open ones otherwise). `--slurp` joins the pages into one valid file (without it the file is several JSON lists back to back, which Tiimi rejects as "not valid JSON"). GitHub's list also contains pull requests; Tiimi skips them and tells you how many. For several repositories, save one file each and import them one after another.
3. **Import it.** In Tiimi, open Settings → Import, choose **GitHub Issues**, pick `github-issues.json`, and type `OWNER/REPO` if it asks.
4. **Read the preview** (below). Nothing has been written.
5. **Confirm.** Then see [After the import](#after-the-import).

Command-line equivalent, with a Tiimi data folder `<dir>`: `tk tiimi import <dir> github github-issues.json` previews; add `--yes` to apply.

## From Linear

1. **Create a personal API key** in Linear: Settings → Account → Security & access → Personal API keys. Read access is enough. Treat it like a password.
2. **Get `scripts/linear-export.py`** from the Tiimi repository. It needs only Python 3, reads your issues from Linear, changes nothing in Linear, writes one file that only you can read, and never stores the key. The key goes in an environment variable, not on the command line, so it stays out of your shell history. Tiimi itself never sees the key.
3. **Save the issues:**

   ```sh
   LINEAR_API_KEY=your-key python3 scripts/linear-export.py --out linear.json
   ```

   Add `--team ENG` (the letters before the issue number) to save one team. Tiimi imports at most 5,000 issues at once; if you have more, the script stops at 5,000 and says so. Save one team at a time and import the files in turn.
4. **Import it.** Settings → Import → **Linear**, pick `linear.json`.
5. **Read the preview**, then confirm.

Command-line equivalent: `tk tiimi import <dir> linear linear.json` (add `--yes` to apply).

Linear's own CSV export is not read: Tiimi reads the data Linear's API returns, which carries the states, priorities, parents and assignees the import needs.

## Jira

There is no Jira importer. Jira's statuses, workflows, fields and sprints have no accurate mapping in Tiimi yet, and an import that guessed would lose most of what you have. The `tk` command line keeps working with Jira exactly as before (`tk mode jira`), so existing Jira users are not cut off.

If you want to bring Jira work into Tiimi today, the honest options are to file the issues that matter by hand (or have an agent do it from a list you give it), and to tell us which Jira export you would use; an importer is backlog item B067.

## What the preview tells you

The preview is the whole decision. It lists, before anything is written:

- how many issues would be **created**, **updated**, **left alone**, **kept as Tiimi's copy** and **skipped**, and why each skipped record was skipped;
- where each of the tracker's states **will land** (you can send a state somewhere else: Draft, Triage, Done or Canceled);
- which assignees have **no person** in Tiimi (map them to a teammate, or leave them unowned: their names stay in the issue's record);
- which fields have **no home** in Tiimi and are kept in the record only.

Confirming writes exactly what was shown. If the file, your choices or the workspace changed in the meantime, Tiimi asks you to preview again instead of writing something different.

## After the import

- **Open work arrives in Triage; closed work arrives as Done or Canceled.** Imported work is never Ready, In progress or In review, so nothing becomes claimable by an agent, or scheduled, until a person decides. Linear's "In Progress" issues also arrive in Triage (the source's state is kept in the record).
- **Make the work you want done Ready.** Open an issue, fill in what Ready needs (an owner, a priority and acceptance criteria, plus anything your workspace requires), then make it Ready. Backlog → Triage is the quickest way through a pile.
- **Every issue keeps the tracker's whole record**, including comments, labels, milestones and relations, even though Tiimi has no place for them yet. The issue's provenance section says where it came from and what the tracker's status was.
- **Labels** are used only to choose the type and priority (by mapping, or Tiimi's plain defaults); they are otherwise kept in the record. Comments are kept, not shown as Tiimi comments.
- **Linear parents** are linked when the parent is in the same file or was imported before; otherwise the child is imported on its own with a note.

### Doing it again

Importing the same file again does nothing. Saving a fresh file later and importing it brings in new issues and changes to issues **nobody has touched in Tiimi**. An issue you edited or claimed keeps your copy; the newer record is stored beside it and the issue says "changed at the source". Deletions are not carried over, and Tiimi does not write back to the tracker: this is a move, not a two-way sync.

## If something goes wrong

| You see | It means | Do |
|---|---|---|
| "the file is not valid JSON" | Usually GitHub's pages without `--slurp`, or a CSV | Save again with the command above |
| "the file is not a list of issues" / "no list of issues in it" | Wrong kind of file | Use the commands above; `gh issue list --json` output has a different shape and is not read |
| Only open issues arrived | The GitHub command lacked `state=all` | Save again with it; re-importing adds the closed ones |
| "at most 5,000 are imported at once, so split it" | Too many records in one file | Split by repository or by Linear team |
| Pull requests are "skipped" | GitHub lists them with issues; they are not issues | Expected |
| "preview again" | The file or workspace changed since the preview | Preview, then confirm again |
| `LINEAR_API_KEY` errors, or "Linear answered 401" | Missing or wrong key | Create a key and set it |

## What has and has not been checked

The importer reads the shapes GitHub's REST API and Linear's GraphQL API document. It is tested against files written from those shapes, and the Linear script was run against a local stand-in for Linear's API (three pages, a wrong key, the size limit) and its output imported by Tiimi. **It has not been run against real GitHub or Linear accounts**, so real exports with fields or sizes we did not anticipate may need a fix: if an import is refused or looks wrong, the preview tells you why and nothing has been written. Jira cannot be imported at all.
