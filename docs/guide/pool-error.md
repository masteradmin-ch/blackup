# A pool shows an error

*Deutsch: [pool-error.de.md](pool-error.de.md)*

You need this when a pool shows "Folder error" or "Possibly removed", or the overview says that something is wrong with it.

As long as there is an error, blackup does not touch the files of this pool. The other pools go on. There is one exception: if only a deleted folder stays, the rest of the pool goes on as well.

## See the message

1. In the window, open the pool. The message is at the top, for example "Folder error: folder path missing".
2. Or in a terminal: `blackup status`. It is below the table, under "Problems:".

## What does it say?

| Message | What it means | What to do |
|---|---|---|
| `folder path missing` | The folder of the pool is not there. Usually its disk is not connected. | Connect the disk. blackup notices it by itself, sometimes only after some minutes. If you moved or renamed the folder, move it back. |
| `folder marker missing` | The folder is there, but not the hidden folder `.stfolder` in it. That is how blackup knows that it is the right folder and not an empty place where a disk should be. | Check that all your files are there. If so, create it again: `mkdir /home/you/documents/.stfolder`. **If files are missing, do not create it:** they would be deleted on all devices. Leave the pool on this device and join again instead. |
| something with `permission denied` | blackup may not read or write there. | Give the folder back to your user: `sudo chown -R "$USER" /home/you/documents` |
| something with `insufficient space` or `no space left` | The disk is full. | Free some space. Syncing goes on by itself. |
| `pool paused: …` | The folder now lies inside another pool or in a protected place, for example because a link was changed. | Undo that change. The pool goes on by itself. |
| `cannot keep ignored files of …`, `… was deleted on another device but stays here …` or `files that were moved aside …` | A folder was deleted on another device, and ignored files in it are in the way here. | [A deleted folder stays](states-and-messages.md#a-deleted-folder-stays) |
| `cannot read pool ledger; …` or `stored invite is unreadable; …` | The list of devices in the pool has not arrived completely. | Switch on another device of the pool and wait. If it stays, look at the [log](something-is-wrong.md#the-log). |
| `own pool log is missing or behind, appends are refused: …` | A file with blackup's own notes was deleted or is too old. | Leave the pool and join it again with a new code. Your files stay. The careful way without leaving is in [Operation, in full](../operation.md#55-a-pool-shows-an-error). |

## "Possibly removed"

Another device says that this one was removed from the pool, but it is not certain yet. Until it is, nothing is synced here.

1. Wait until the other devices are online. Then it becomes either certain or void, by itself.
2. If it was a mistake and you have been removed, join again with a new code, see [Add a second device](second-device.md). Your files are still there.

On the command line this state is called `removed (provisional)`.

## What can go wrong

- **The disk is connected again, but the error stays.** Check that the folder is in the same place as before: `blackup pool list` shows the path. Then run `systemctl --user restart blackup`.
- **Never create the folder anew when the disk is missing.** An empty folder in its place, with `.stfolder` in it, looks as if you had deleted everything, and that would be passed on to all devices. If it has happened: [Look at an earlier day](earlier-day.md).
- **The error comes back again and again.** Look at the [log](something-is-wrong.md#the-log). A disk that disappears by itself may be failing.
