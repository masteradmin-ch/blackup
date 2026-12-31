# Where versions come from

*Deutsch: [where-versions-come-from.de.md](where-versions-come-from.de.md)*

You need this when you wonder why one old version is there and another is not, or how far back you can go.

blackup finds earlier versions in three places. The history of a file names the place in every line.

| Place | What is there | How long it stays |
|---|---|---|
| "on this device" | What a change from another device, or a reset, replaced or deleted here | 7 days unless you change it, shorter if the file changes often |
| "on the hub" | The same, kept by the hub | the hub's own setting, also 7 days by default |
| "in the backup" | The whole pool at the time of each backup | up to 12 months by default, with fewer states the further back you go |

The first two need no backup. The third needs a hub with [backups turned on](turn-on-backups.md), and this device must be [connected to the hub](connect-to-hub.md).

## What this means for you

- **What you change or delete yourself is not kept on your own device.** If you overwrite or delete a file on the laptop, the laptop keeps no copy of it. The other devices do, because the change arrives there from outside. So look for it on the other device, on the hub or in the backup.
- **Ignored files have no versions.** If you delete, rename or move a folder, the other devices move the ignored files inside it aside, for as many days as you keep versions there. They are not in the list of earlier versions: a hint under "Messages" says where they are. See [Files that are not synced](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it).
- **A backup is a picture, not a film.** A backup runs shortly after changes stop, and at least every 6 hours while there are changes. What was saved and overwritten between two backups is not in any of them.
- **Old backups become fewer.** By default every backup of the last 2 days stays, then one per day for 7 days, one per week for 4 weeks and one per month for 12 months.
- **Versions on this device use space here.** They lie in the folder `.stversions` inside the pool folder. That folder is not synced.

## Change how long this device keeps versions

1. Open the pool and choose the tab "Settings".
2. Under "Earlier versions on this device", change "Keep local versions for (days)".
3. Click "Save".

The number counts for this device only. With 0 nothing is kept, except what a reset replaces, and ignored files that were moved aside: they stay for 7 days. A smaller number deletes older versions within the hour, and also ignored files that were moved aside.

On the command line:

```bash
blackup pool set Documents --keep-versions 30d     # or: 36h, off
```

How long backups stay is set on the hub: [When backups run and how long they stay](backup-schedule.md).

## What can go wrong

- **You relied on versions as a backup.** Versions on this device are lost together with this device. Only the hub and its backup are a second place.
- **The disk fills up.** Large files that change often take space in `.stversions`. Keep versions for fewer days.
- **A version is listed but cannot be brought back.** It lies on the hub or in the backup, and the hub cannot be reached. See [Without the hub](without-the-hub.md).
