# States and messages

*Deutsch: [states-and-messages.de.md](states-and-messages.de.md)*

You need this to look up a word that blackup shows. If something is wrong, start with [Start here when something is wrong](something-is-wrong.md).

## The first line of the overview

The menu of the tray icon shows the same words.

| Window | Icon | Meaning |
|---|---|---|
| "Everything is fine" | green | All pools are up to date on this device. |
| "Transferring" | blue | Files are being sent or received. |
| "Starting again" | blue | A pause is over, syncing is coming back. |
| "One thing needs you" | orange | Something waits for you. The list below names it. |
| "Paused until …", "Paused until you resume" | grey | You have paused syncing on this device. |
| "Not running" | grey | The program in the background is not there. |

## States of a device in a pool

| Window | Meaning |
|---|---|
| "Up to date" | It has all files. |
| "3 files missing" | It does not have all files yet. |
| "Offline" | It cannot be reached: off, without a network, or paused. |
| "Paused" | This device is paused. |
| "Unknown" | blackup does not know the state right now. |
| "Not in this pool" | The device is only in other pools. |

"Last up to date" says when it last had everything.

## States of a pool

| Window | Command line | Meaning |
|---|---|---|
| "Up to date" | `idle` | Nothing to do, everything is there. |
| "Transferring (40%)" | `syncing`, `sync-preparing` | Files are arriving. |
| | `scanning` | Looking for changes in the folder. |
| | `sync-waiting` | Just joined, waiting for the list of files. |
| "Joining" | `waiting-for-member` | Waiting for a device that lets this one in. |
| "Not admitted" | status `rejected` | This device was not let in. [What to do](joining-does-not-finish.md) |
| "Folder error" | `error` | The folder cannot be used: [What to do](pool-error.md). Or a [deleted folder stays](#a-deleted-folder-stays) here. |
| "Possibly removed" | `removed (provisional)` | Another device says that this one was removed. [What to do](pool-error.md#possibly-removed) |
| "Paused" | `paused` | This device is paused. |
| "Paused, needs you" | `paused` | Paused, and something waits for you as well. |
| "Leaving" | status `leaving` | This device is just leaving the pool. |
| "Removed" | status `removed` | This device is no longer in the pool. The files stay. |
| "Unknown" | `unknown` | blackup does not know, for example because Syncthing is not running. |

"Open for new devices" and "Closed for new devices" say whether somebody with an invite code can join.

### A deleted folder stays

If a folder is deleted, renamed or moved on another device, blackup moves the [ignored files](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it) in it aside on this one. If something goes wrong, the pool shows one of these messages. Everything else in the pool goes on syncing.

| Message | What it means | What to do |
|---|---|---|
| `cannot keep ignored files of "House": …` | The files in `House` cannot be moved aside. The reason is at the end. | See below. |
| `"House" was deleted on another device but stays here: …` | Something ignored is in `House`, but blackup does not find it. | Move what you need out of `House`, then delete `House` on this device. |
| `files that were moved aside are not safe yet: …` | Files were moved aside, but some look like earlier versions, and Syncthing may delete them. blackup tries again every 10 minutes. | Copy the folder `.stversions/.blackup-ignored` to a place outside the pool. |

For the first message, look at the reason:

- `permission denied`: the folder belongs to another user. Give it back to yours: `sudo chown -R "$USER" /home/you/Documents/House`. blackup tries again after 10 minutes.
- `is on another file system or mounted there`: another disk or another folder is mounted inside `House`. Unmount it.
- Something else, or the message stays: move what you need out of `House` yourself, then delete `House` on this device.

When the cause is gone, the message disappears by itself. That can take up to about an hour.

## States of a backup

| Window | Command line | Meaning | What to do |
|---|---|---|---|
| "Backed up" | `OK` | The last backup worked. | Nothing |
| "Waiting for the next backup" | `PENDING` | There are changes; the backup comes soon. | Nothing |
| "Backing up now" | `RUNNING` | It is running. | Nothing |
| "Failing" | `FAILING` | It did not work. The hub tries again after 5 minutes, 15 minutes, 1 hour, then every hour. | Read the reason: `blackup backup status` on the hub. Often the Storage Box cannot be reached or is full. |
| "Configuration error" | `CONFIG ERROR` | It cannot work like this: a wrong key, a missing place. The hub does not try again by itself. | Fix the cause, then on the hub `blackup backup run Documents` |
| "Needs a look" | `SUSPICIOUS` | The pool is suddenly empty or much smaller. Old backups are kept. | Are files missing by mistake? [Bring them back](earlier-day.md). Was it intended? On the hub: `blackup backup run Documents --accept-shrink` |
| "Backup off" | `DISABLED` | No backup of this pool is made. | [Turn on backups](turn-on-backups.md) |

## Messages

These are the titles of messages, in the window under "Messages", by email and on the phone. The window shows them in its own language; by email and on the phone they are always in English. "Backup settings of … changed", "Resolved: …" and "Reminder: …" are only sent and do not appear in the window. "Documents" and "home-server" stand for your names.

| Title | What to do |
|---|---|
| "Backup of Documents is failing" | It has not worked for 6 hours. See "Failing" above. |
| "Backup of Documents has a configuration error" | See "Configuration error" above. |
| "Backup of Documents needs a look" | See "Needs a look" above. |
| "Backup of Documents is stopped: its status file cannot be read or written" | Usually the disk of the hub is full or a file is damaged. The reason is in `blackup backup status` on the hub. |
| "Backups are off: the backup settings file is invalid" | The settings on the hub are damaged. See the log of the hub. |
| "Low disk space on home-server" | Free some space there. |
| "Syncing on laptop has been paused for over 24 hours" | Resume, or leave it if you meant it. |
| "Syncing on laptop has not started again after a pause" | [blackup does not start](does-not-start.md#after-a-pause) |
| "laptop has not been seen for over 3 days" | A hint: switch it on once in a while, or remove it from the pool. |
| "Files of Documents that are not synced were kept" | A hint: a folder was deleted or renamed on another device, and ignored files were in it. The text says where they are now and until when. If you need them, [get them back](ignored-files.md#get-the-files-back). |
| "Backup settings of Documents changed" | A hint: another device has changed them. If it was not you, look which device it was. |
| "Notifications are off: the notification settings file is invalid" | Set up the ways again: [Get told when something is wrong](alerts.md) |
| "The alarm log cannot be used", "The alarm log could not be read; earlier alarms are not shown" | Check disk space and permissions of `~/.local/state/blackup/notify`. |
| "Resolved: …" | It is over. |
| "Reminder: …" | It is still so, and nobody has acknowledged it. |

"Alarms" need you. "Hints" are good to know.
