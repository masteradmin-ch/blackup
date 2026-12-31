# Update several devices

*Deutsch: [update-several-devices.de.md](update-several-devices.de.md)*

You need this when a new version is out and you have more than one device, above all if you have a hub.

## The order

1. **The hub first**, if you have one. Some functions of the devices need a hub that knows them.
2. **Then the other devices, one after the other.** Check each before you go on.

Devices with different versions go on syncing with each other, so usually there is no hurry.

**Coming from 0.8.0 or older? Then update all devices on the same day.** Since version 0.8.1, [ignored files](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it) are kept for a while when their folder is deleted on another device. Each device protects only its own files, and only once it is updated itself. Until then it still deletes them for good.

## Update the hub

The hub is not updated in the window and not with `blackup update`. You do it from the computer from which you set it up. There you need the copy of the source code (`git clone`) you used then, and Go. In that folder, with the number of the new version:

```bash
git fetch --tags
git checkout v0.8.1
scripts/hub/setup.sh blackup@hub.example.org --name home-server
git checkout main
```

Use the same address and options as the first time. Since version 0.8.1 you may leave out `--name`: the hub keeps its name. An older version calls it `hub` again. The settings and the pools of the hub stay.

More: [Look after the hub](look-after-the-hub.md).

## Update the other devices

On each device:

1. In the overview, click "Update now", or run `blackup update` in the terminal.
2. When it is done, click "Restart window".
3. Check that everything works. The overview should say "Everything is fine".

On the command line you check it like this:

```bash
blackup version
blackup status
```

Then take the next device. Details: [Updates](updates.md).

## What can go wrong

- **"the hub runs an older blackup without this feature; update blackup on the hub".** Update the hub. Until then only this one function is missing, and syncing goes on.
- **The tab "Earlier versions" says that the hub runs an older blackup.** The same applies: update the hub.
- **The hub still shows the old version afterwards.** `setup.sh` installs what is in your folder. You did not run `git checkout` with the new version before.
- **An error on one device.** Leave the others on the old version for now. The old one comes back by itself on this device, see [Updates](updates.md#what-can-go-wrong).
