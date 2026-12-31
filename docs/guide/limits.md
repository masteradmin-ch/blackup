# Limits

*Deutsch: [limits.de.md](limits.de.md)*

You need this before you rely on blackup: here is what it does not do.

## In general

- **Linux only.** 64-bit Intel or AMD. There is nothing for Windows, macOS or phones.
- **Syncing is not a backup.** What you delete or damage on one device is soon deleted or damaged on all. Only the hub's backup goes back further.
- **No sharing with others through a link.** Whoever is in a pool has all files in it and can change and delete them. Every member can also admit and remove devices.
- **Files are not locked.** If two people change the same file at the same time, there are two versions, and you choose. See [One file, two versions](conflicts.md).
- **A removed device keeps its files.** It gets nothing new, but blackup cannot delete anything from afar.
- **Pools cannot lie inside each other.** Some places are refused as well, for example your whole home folder.
- **Hard links** (one file under several names) arrive on the other devices as separate files.

## The hub

- **It can read everything** in its pools. The files lie there unencrypted, and it knows the key to the backup.
- **It is the only one that makes backups,** unless you set up another device for it as well. If the hub is off, there are no backups. Only Uptime Kuma tells you that.
- **Whoever takes over the hub can delete the backups too.** If you need protection against that, keep another copy in another place.
- **It is set up on the command line,** and you look after it yourself: operating system, disk space, account for the storage.

## Backups

- **Only tested with a Hetzner Storage Box.** Another storage place may work, but nobody has tried it.
- **Without both keys a backup can be worthless.** Without the passphrase nobody can read it. The paper key is needed as well if the key inside the backup is damaged. See [Turn on backups](turn-on-backups.md).
- **Not every save is in a backup.** What is created and deleted between two backups is in none.
- **Files that are being written** during a backup may be in it half finished. The next backup has them whole. This matters above all for databases.
- **A full Storage Box is not announced in advance.** The backup fails, and you are told after 6 hours.

## Earlier versions

- **Without a connection to the hub** only what this device kept itself can be brought back.
- **A reset deletes nothing.** Files that did not exist then stay. So a folder is not an exact copy of that day.
- **What you change or delete yourself is not kept on your own device,** only on the others, on the hub and in the backup.
- **Ignored files have no versions.** If a folder is deleted, renamed or moved, the other devices [move the ignored files inside it aside](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it), normally for 7 days, and then delete them. What is in `node_modules` and similar folders is deleted at once. Devices with version 0.8.0 or older delete all of them at once.
- **What a reset replaces** stays only on the device where you did it, normally for 7 days.
- **A change that leaves size and time of a file the same** is not noticed as a new version.
- **Very long paths** (over 4096 characters) are in the backup but not in the list.
- **Very large pools need memory.** With 500 000 files it can be about 1 GB while you browse earlier versions.

The complete list with all details: [Backup, in full](../backup.md#8-limits) and [The hub, in full](../hub.md#9-limits).
