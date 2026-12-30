# Get an older version of a file

*Deutsch: [older-version.de.md](older-version.de.md)*

You need this when a file still exists but was better yesterday: overwritten, broken or saved with the wrong content.

## Find the version

1. Open the pool and choose the tab "Earlier versions".
2. Go to the file, or type a part of its name in "Search the whole pool".
3. Click the file name or "History" in its row.
4. Each line is one version, with the time it was changed, its size and where it is kept.

The window cannot show what is inside an old version. To see it, take a copy and open that. There are three ways to get a version back.

| Button | What happens | When it fits |
|---|---|---|
| "Copy next to it" | The old version appears in the same folder under a name with its date. Nothing is replaced. | You want to compare, or you are not sure. |
| "Reset" | The old version takes the place of the current file, on all devices. | You are sure the old one is right. |
| "Save elsewhere…" | The old version goes into a new folder at a place of your choice outside the pools. | Only this device should have it. |

## Put a copy next to it

[Film: Put an older version next to the file](https://blackup.app/films/en/explorer-copy.mp4)

The film opens the history of `budget-2026.ods` and clicks "Copy next to it" in the line of an older version. A second file with the date in its name, `budget-2026_2026-12-20_10-41.ods`, appears beside the first. The current file is untouched.

The copy is a normal file in the pool, so your other devices get it too. Delete it when you no longer need it.

## Reset the file

[Film: Reset a file to an older version](https://blackup.app/films/en/explorer-reset.mp4)

The film clicks "Reset" in the line of an older version. A question appears that says what is replaced and that this applies to all devices in the pool. Only the second click on "Reset" changes the file.

What is replaced is not lost. This device keeps it as an earlier version, normally for up to 7 days, shorter if the file changes often. You find it in the same history, marked "on this device".

## Save it somewhere else

[Film: Save an older version in another folder](https://blackup.app/films/en/explorer-elsewhere.mp4)

The film clicks "Save elsewhere…" and chooses a folder. blackup makes a new folder in it for the copy. The message at the end says where the copy is and under which name. The pool does not change.

## On the command line

```bash
blackup pool versions Documents budget-2026.ods                               # list them, with an ID each
blackup pool restore Documents budget-2026.ods --at "yesterday 18:00" --beside    # a copy next to it
blackup pool restore Documents budget-2026.ods --at "yesterday 18:00" --in-place  # reset the file
blackup pool restore Documents budget-2026.ods --at "yesterday 18:00" --to ~/old  # into another folder
```

Add `--dry-run` to see what would happen without changing anything. Instead of `--at` you can name one version from the list with `--version`. More in [On the command line](versions-command-line.md).

## What can go wrong

- **"The file is already as it was then. There is nothing to reset."** The version you chose has the same content as the current file. Pick an older one.
- **"This folder is part of a pool. Choose another one: …"** "Save elsewhere…" needs a folder outside all pools. Use "Copy next to it" if you want the copy inside the pool.
- **"A restore is already running in this pool."** Wait until it has finished, or cancel it.
- **The version you want is missing.** Backups do not keep every single save. A file changed ten times between two backups has only its last state in the backup. See [Where versions come from](where-versions-come-from.md).
