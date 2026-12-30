# Earlier versions are missing

*Deutsch: [versions-missing.de.md](versions-missing.de.md)*

You need this when the tab "Earlier versions" shows a notice, offers no earlier days, or does not have the version you are looking for.

## There is a notice above the list

| Notice | What to do |
|---|---|
| "No hub is set up" | This device knows no hub, so you see only what it kept itself. If you have a hub: [Connect a device to the hub](connect-to-hub.md). If not: [Do I need a hub?](need-a-hub.md) |
| "The hub cannot be reached" | See below. |
| "The hub took too long to answer" | It is busy, or the connection is slow. Try again later. |
| "The hub runs an older blackup" | Update the hub: [Look after the hub](look-after-the-hub.md) |
| "No earlier states yet" | There is no backup of this pool. "The hub has no backup of this pool yet." goes away after the first one: [Turn on backups](turn-on-backups.md) |
| "This list is not complete" | Normal right after an update or a restart. Wait a few minutes. If it stays, see below. |
| "The hub did not send its list" or "… its new list" | It may be busy; blackup asks again by itself. If it stays, look at the [log](something-is-wrong.md#the-log) here and on the hub. |
| "The hub’s list cannot be read" | This device and the hub have versions of blackup that are too different. Update both. |
| "The hub’s list is too large" | Ask for a single file: `blackup pool versions Documents budget-2026.ods` |
| "Looking for earlier states…" | Wait. The list is being fetched. |

On the command line `blackup pool browse` says the same in one line.

## The hub cannot be reached

Asking the hub for versions uses SSH, not the connection for syncing. So the hub can be "Up to date" on the overview and still not answer here. Find the reason:

```bash
blackup backup status --via-hub
```

| The reason contains | What to do |
|---|---|
| `Host key verification failed` | This device has not met the hub yet. Do step 1 of [Connect a device to the hub](connect-to-hub.md). |
| `Permission denied` | The hub does not know the key of this device. Do step 3 of the same page. |
| `Could not resolve hostname` | The name of the hub is wrong or you have no internet. `blackup backup remote show` shows the name. |
| `Connection timed out`, `Connection refused` | The hub is off, or its SSH cannot be reached from where you are. |
| `the hub is busy …` | Try again in a minute. |

If the host key has really changed, for example because the hub was set up again, SSH warns you loudly. Make sure that this is the reason before you remove the old key with `ssh-keygen -R hub.example.org`.

Until the hub answers, this still works: [Without the hub](without-the-hub.md).

## "This list is not complete" stays

Something is missing in blackup's own list of the backups. The backups themselves are not affected. On the device that makes the backups, usually the hub:

```bash
blackup backup reindex Documents
```

If the notice says "Some entries are not in this list because their path is too long. The backup has them.", rebuilding does not help. Only borg can get these files out: [Emergency: files without blackup](emergency.md).

## There is no notice, but the version is not there

- **It is older than the backups.** They go back to the day you turned them on, and become fewer with time.
- **It was overwritten too quickly.** Between two backups only the last state counts.
- **You changed or deleted the file on this device.** This device keeps no copy of what you change or delete yourself. Look at the entries "on the hub" and "in the backup", or on another device.
- **The file was renamed.** Its earlier versions are under its old name. Search for that.
- **The file is not synced.** See [Files that are not synced](ignored-files.md).

More about this: [Where versions come from](where-versions-come-from.md).
