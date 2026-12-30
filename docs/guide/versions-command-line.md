# On the command line

*Deutsch: [versions-command-line.de.md](versions-command-line.de.md)*

You need this when you work without a window, for example over SSH, or want to bring back files in a script.

Three commands do it: `browse` looks around, `versions` lists the versions of one path, `restore` brings something back.

## Look around

```bash
blackup pool browse Documents                              # as it is now, with deleted files
blackup pool browse Documents "Garden house"               # only this folder
blackup pool browse Documents --search budget              # search names in the whole pool
blackup pool browse Documents --at "2026-12-20 18:00"      # as it was then
```

The answer looks like this:

```
Now
NAME             CHANGED           SIZE    NOTE
Invoices/        2026-12-20 10:57  1 file
Trip to Norway/  -                 1 file  Deleted before 2026-12-20 10:58
budget-2026.ods  2026-12-20 10:41  10 B
```

## List the versions of a file or folder

```bash
blackup pool versions Documents budget-2026.ods
```

Each line begins with an ID. It says where the version is kept: `local:` on this device, `hub:` on the hub, `backup:` in the backup. `current` is the file as it is now.

## Bring something back

Say **what**, **from when** and **to where**.

| From when | |
|---|---|
| `--version <id>` | exactly this version, with an ID from `pool versions` |
| `--at <time>` | the newest version at or before this time |

| To where | |
|---|---|
| nothing | a new folder under `~/blackup-restore/`; the pool stays as it is |
| `--to <folder>` | this folder; it must be empty or new, and outside all pools |
| `--beside` | next to the original, with the date in its name |
| `--in-place` | the old place, on all devices; what is replaced is kept on this device as an earlier version |

A time can be written like this: `"2026-12-20 18:00"`, `2026-12-20` (the start of that day), `"today 14:00"`, `"yesterday 18:00"`, or `15m`, `2h`, `3d` for that long ago.

```bash
blackup pool restore Documents budget-2026.ods --at 2d
blackup pool restore Documents "Trip to Norway" --at "2026-12-20 18:00" --in-place --dry-run
blackup pool restore Documents "Trip to Norway" --at "2026-12-20 18:00" --in-place
blackup pool restore Documents . --at "2026-12-20 18:00" --to ~/documents-december
```

- **`--in-place` does not ask.** Run it with `--dry-run` first: it shows what would happen and writes nothing.
- `--in-place` deletes nothing. Files that did not exist then stay.
- The dot stands for the whole pool.
- `--beside` asks from 1 GB on, because the copy goes to all devices. `--yes` answers the question.

## What can go wrong

- **"there is no state at or before …"** The oldest backup is newer than the time you gave. The message names the oldest one.
- **"restore target must be outside the pool; use --in-place to write into the pool"** Choose another folder for `--to`, or use `--beside`.
- **"the hub is not reachable, so hub/backup versions are unknown"** `--at` needs the hub. Choose a `local:` version, or try later. See [Without the hub](without-the-hub.md).
- **A name with spaces is not found.** Put it in quotation marks.
- **A line about the hub or an incomplete list appears.** See [Earlier versions are missing](versions-missing.md).

All details, for example what is left out and how names are chosen: [Backup, in full](../backup.md#6-versions-and-restore).
