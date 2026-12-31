# What happens to your files

*Deutsch: [your-files.de.md](your-files.de.md)*

Read this before you put files that matter into a pool. It says when files are merged, replaced or deleted, and where that can cost you something.

## The rule

All devices in a pool should have the same files. What you do on one device, blackup repeats on all others:

| You do this on the laptop | This happens on the desktop | The old content is kept |
|---|---|---|
| create a file | the file appears | (there is none) |
| change a file | the file is replaced | on the desktop, for 7 days |
| delete a file | the file is deleted | on the desktop, for 7 days |
| rename or move a file or folder | it is renamed or moved | the content stays the same; [ignored files](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it) in the folder are moved aside on the desktop, for a while, normally 7 days |

Look at the last column. **Your own device keeps nothing of what you change or delete there yourself.** The other devices keep it, because for them the change comes from outside. So look for a deleted file on another device, or on the hub.

Kept versions lie in the hidden folder `.stversions` inside the pool folder. You see them in the window under "Earlier versions", see [Find a deleted file](deleted-file.md). You set the number of days on each device for itself: [Where versions come from](where-versions-come-from.md).

## When you join with a folder that is not empty

You can join a pool with a folder that already has files. Joining deletes nothing. blackup merges both sides, file by file:

- **A file exists only in the pool:** it comes to this device.
- **A file exists only here:** it goes to all other devices.
- **A file is the same on both sides:** nothing happens.
- **A file is different:** both versions stay. The one that was changed last keeps the name. The other one lies next to it with `sync-conflict` in its name, on all devices. You then decide: [One file, two versions](conflicts.md).

This has a consequence that surprises many people: **files you deleted long ago come back** if they still lie in the folder of the new device. blackup cannot know that you no longer want them. If the folder on the new device is only an old copy, join with an empty folder instead.

You cannot undo a merge with one click. If you are not sure, copy the folder to another place first.

## When two devices change the same file

If two devices change the same file before they have exchanged it, blackup does not throw away either version. You choose later: [One file, two versions](conflicts.md).

It does not merge texts. Two people who write in the same document at the same time get two versions.

## Where you can lose something

- **You delete files on one device to free up space there.** Then they are deleted on all devices. If a device should no longer have the files, [leave the pool](pool-devices.md#leave-a-pool) there first.
- **You delete a file, and nobody notices for a week.** Then it is gone from all devices. Only a hub with backups still has it.
- **A file is overwritten several times while the other device is off.** The other device gets only the last content. It never sees what was in between.
- **An ignored file lies in a folder that you delete, rename or move on another device.** Then the device it lies on moves it aside, keeps it for a while, normally 7 days, and then deletes it. The hint under "Messages" is easily overlooked, and the file is in no backup. Devices with version 0.8.0 or older delete it at once. See [Files that are not synced](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it).
- **The number of days is set to 0.** Then replaced and deleted files are gone at once. Only ignored files that were moved aside still stay for 7 days.
- **All devices are in the same place.** Fire or theft takes them all.

So blackup is not a backup by itself. It becomes one with a [hub that makes backups](turn-on-backups.md).

## What stays private

- The connections between your devices are encrypted.
- Everybody who has the invite code gets all files while the pool is open. [Close the pool](second-device.md#close-the-pool-when-everybody-is-in) when all your devices are in.
- On every device, and also on a hub, the files lie unencrypted. Whoever can use that device can read them.

## When a device leaves

If a device leaves a pool or is removed, the files stay in its folder. Only syncing stops. See [Devices in a pool](pool-devices.md).

## What can go wrong

- **A file does not arrive.** It may be on the ignore list, or it is still being transferred: [What happened, what is missing](activity.md).
- **You deleted something by mistake.** Do not wait. Go to another device and [bring it back](deleted-file.md).
- **You joined with the wrong folder.** [Leave the pool](pool-devices.md) on this device at once. What has already arrived stays on both sides, and you have to delete it by hand.
