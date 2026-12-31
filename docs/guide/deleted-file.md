# Find a deleted file

*Deutsch: [deleted-file.de.md](deleted-file.de.md)*

You need this when a file or folder is gone and you want it back, even if you no longer know where it was.

[Film: Find a deleted folder and bring it back](https://blackup.app/films/en/explorer-bring-back.mp4)

In the film the folder `Trip to Norway` is missing from the pool Documents. Typing `norway` in the search box finds it, marked as deleted. "History" shows its last state, and "Bring back" puts the folder back where it was.

## In the window

1. Open the pool and choose the tab "Earlier versions".
2. Type a part of the name in "Search the whole pool". Capital letters do not matter.
3. Deleted files and folders are grey and carry the word "Deleted" and, as far as it is known, when that happened. "Show deleted" must be ticked; it is unless you changed it.
4. Click "History" in the row. You see every state that still exists and where it is kept.
5. Click "Bring back" in the line of the state you want, usually the newest. The window says what comes back.
6. Click "Bring back" once more to confirm.

The file is back in its old place, and soon on all other devices in the pool as well.

Is it a folder and you want to see what is in it first? Click "Look" in its history. That changes nothing.

Do you want the content without putting it back into the pool? Choose "Save elsewhere…" and pick a folder outside all pools.

## On the command line

Search, look at the states, then bring one back:

```bash
blackup pool browse Documents --search norway
blackup pool versions Documents "Trip to Norway"
blackup pool restore Documents "Trip to Norway" --version backup:Documents-2026-12-20T09:41:00Z --in-place
```

The second command lists the states. Copy the text from the column `ID` into the third one. Without `--in-place` the files go to a new folder under `~/blackup-restore/`, and the pool stays as it is.

## What can go wrong

- **"Nothing found."** Try a shorter part of the name. If it still does not appear, the file may have been deleted before the first backup, or its versions have expired. See [Where versions come from](where-versions-come-from.md).
- **The search finds only a few files.** Without a hub, blackup knows only what this device kept, and it keeps nothing that you deleted on it yourself. Look on another device of the pool: it has kept the file. See [Without the hub](without-the-hub.md).
- **"Not possible right now: the hub cannot be reached."** The state lies on the hub or in the backup. Try again when the hub is reachable. See [Earlier versions are missing](versions-missing.md).
- **The file was never in the pool.** Files that match the ignore list are not synced and have no versions. If their folder was deleted on another device, you may still [get them back](ignored-files.md#get-the-files-back) for a few days.
