# Look after the hub

*Deutsch: [look-after-the-hub.de.md](look-after-the-hub.de.md)*

You need this from time to time: to update the hub, check it, pause it, or remove it.

All of it happens on the command line. "On your computer" means: in the folder with blackup's scripts, see [Set up a hub](set-up-a-hub.md). "On the hub" means after `ssh blackup@hub.example.org`.

## Check it

On the hub:

```bash
blackup status                 # is everything running, are there alarms?
blackup backup status          # when was the last backup of each pool?
df -h                          # how much disk space is left?
```

The window shows the same for the most part: the hub in the overview, its backups under "Hub & backup", its alarms under "Messages". Better still, let the hub [tell you](alerts.md).

Once or twice a year, bring back a file from the backup as a test. A backup that nobody has ever read is only a hope.

## Update it

Update the hub first, then your other devices. The hub does not update itself, and `blackup update` refuses to run there. On your computer:

```bash
git fetch --tags
git checkout v0.8.0            # the version you want
scripts/hub/setup.sh blackup@hub.example.org --name home-server
```

Since version 0.8.1 the hub keeps its name if you leave out `--name`. With an older version, **always give the same `--name` as the first time**: without it the hub is called `hub` again. Files and settings stay as they are.

Then update the other devices, see [Updates](updates.md). For the operating system of the hub you are responsible yourself.

## Pause it

On the hub:

```bash
blackup pause --for 1h
blackup resume
```

While it is paused the hub passes nothing on and makes no backups. Bringing back earlier versions still works. The other devices show it as offline.

## Take a pool off the hub

On another device in the pool:

```bash
blackup pool remove Documents home-server
```

The hub no longer gets anything of this pool. The files it already has stay there until you delete them, and the backups stay too. The invite code is renewed, so old codes no longer work.

## Lock a device out

If a device is lost or stolen, remove it from every pool: `blackup pool remove Documents laptop`. With that it also loses access to the hub's versions of this pool. The files that are already on the device cannot be deleted from afar.

To take away only the access to the hub, on your computer:

```bash
scripts/hub/allow-restore.sh blackup@hub.example.org --client you@laptop --remove
```

If the laptop cannot be reached any more, delete its line in the file `~/.ssh/authorized_keys` on the hub. It is the line that contains `--device` and the ID of the laptop. `blackup pool show Documents` shows how the ID begins, as long as the laptop is still in the pool. Leave the lines without `--device` alone: with them you log in to the hub yourself.

## Remove the hub

1. Take all pools off the hub, as above.
2. On your computer:

   ```bash
   scripts/hub/remove.sh blackup@hub.example.org                                 # blackup itself
   scripts/hub/create-service-user.sh admin@hub.example.org --remove             # its account
   ```

Without anything more, the files stay on the hub. `--purge` deletes them as well: the first script then shows a list and asks you to type `yes`. The second script does not ask: with `--purge` it deletes everything in the home folder of the account.

**Before you use `--purge`:** it also deletes the passphrase and the keys that lie on the hub. Without the passphrase nobody can read the backups any more. So check first that the passphrase and the paper key of every pool are in your password manager, see [Turn on backups](turn-on-backups.md). Check, too, that another device has all the files.

The backups in the Storage Box are never touched; delete them there yourself if you no longer want them.

Look first with `--dry-run` if you are not sure.

## What can go wrong

- **The hub is suddenly called `hub`.** An update with a version before 0.8.1 ran without `--name`. Run `setup.sh` again with the right name.
- **The hub shows an old version after the update.** The scripts install what is checked out in the folder. Look with `git describe` and check out the version you want.
- **The hub does not come back.** On the hub: `systemctl --user status blackup` and `journalctl --user -u blackup`. See [blackup does not start](does-not-start.md).
- **The disk is full.** Syncing on the hub stops, nothing is deleted. Free some space or take a pool off the hub.

All details: [The hub, in full](../hub.md).
