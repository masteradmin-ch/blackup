# Look at an earlier day

*Deutsch: [earlier-day.de.md](earlier-day.de.md)*

You need this when you know when things were still right, but not which files changed since: you see the whole pool as it was at that time.

These states come from the hub's backups. Without a hub that makes backups there are none; see [Without the hub](without-the-hub.md).

[Film: Look at the pool as it was on an earlier day](https://blackup.app/films/en/explorer-day.mp4)

The film clicks "State: now", which opens a calendar. Days with a state are bold. After a click on such a day and on a time, the list shows the pool as it was then. The folder `Garden house` is opened, and "Back to now" returns to today.

## In the window

1. Open the pool and choose the tab "Earlier versions".
2. Click "State: now". A calendar opens. "Bold: there is a state from this day."
3. Click a bold day. The newest state of that day opens at once, and its times appear below the calendar.
4. Click a time if you want an earlier one.
5. A line above the list says "This is how the pool looked on …". Open folders and files as usual. Looking changes nothing on your devices.
6. Click "Back to now" when you are done. The arrows beside the date go one state back or forward.

From here you can take back a single file, as in [Get an older version of a file](older-version.md), or everything at once.

## Reset a folder or the whole pool

[Film: Reset a folder to an earlier state](https://blackup.app/films/en/explorer-reset-folder.mp4)

In the film a folder is open in an earlier state. "Reset folder" first counts what would change: how many files come back, how many get their old content, and how many stay because they did not exist then. The film pauses on these numbers, then confirms.

1. Choose the state and open the folder. For the whole pool, stay at the top.
2. Click "Reset folder", or "Reset whole pool" at the top.
3. Read the numbers. If something cannot be restored, "Which and why" names it.
4. Click "Reset".

What the reset does:

- Files that changed since then get their old content.
- Files that were deleted since then come back.
- **Files that were added since then stay.** A reset deletes nothing, so the folder can contain more afterwards than it did at that time.
- This applies to all devices in the pool.

What was replaced stays on this device, and only on this one, as an earlier version: normally for up to 7 days, shorter if a file changes often. You find it in the "History" of each file, marked "on this device". On disk it lies in the folder `.stversions` inside the pool folder.

## Take a copy of the whole pool

[Film: Save a copy of an earlier state on this device](https://blackup.app/films/en/explorer-copy-pool.mp4)

The film chooses an earlier state and clicks "Save a copy on this device". All files of that state go to a new folder in your Downloads folder, or in `~/blackup-restore` if there is no usable Downloads folder. The question before it names the place. The pool and your other devices do not change.

This is the careful way: copy first, compare in peace, and take what you need.

## On the command line

```bash
blackup pool browse Documents --at "2026-12-20 18:00"
blackup pool restore Documents "Garden house" --at "2026-12-20 18:00" --in-place --dry-run
blackup pool restore Documents "Garden house" --at "2026-12-20 18:00" --in-place
blackup pool restore Documents . --at "2026-12-20 18:00" --to ~/documents-december
```

`--dry-run` shows the numbers and changes nothing. The dot in the last line stands for the whole pool.

## What can go wrong

- **No day is bold.** There is no backup of this pool yet, or this device has no access to the hub. See [Earlier versions are missing](versions-missing.md).
- **"This state no longer exists."** Old backups are thinned out. Choose a neighbouring state. See [When backups run and how long they stay](backup-schedule.md).
- **"There is not enough free space."** A copy of a whole pool needs as much space as the pool had. Free some space, copy only one folder, or use the command line with `--to` and a folder on another disk.
- **You reset the wrong folder.** Reset it again, to the newest state from before your mistake. For changes made after that backup, open the "History" of the file and reset it to the version "on this device".
