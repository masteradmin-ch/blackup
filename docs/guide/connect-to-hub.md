# Connect a device to the hub

*Deutsch: [connect-to-hub.de.md](connect-to-hub.de.md)*

You need this once per device, so that it can show the hub's backups and bring files back from them.

Being in the same pool as the hub is not enough. Syncing works already. Asking the hub for earlier versions goes over a second, separate connection, with a key that can do nothing else.

[Film: Connect this device to the hub](https://blackup.app/films/en/hub-connect.mp4)

The film opens "Hub & backup", types the address of the hub under "Access to the hub" and clicks "Set up". The window shows a line of text, which is copied and added on the hub. A moment later the pool is shown as "Backed up".

## In the window

The device must be able to reach the hub over SSH.

1. On the device, open a terminal and connect to the hub by hand. This makes the key and lets the device get to know the hub:

   ```bash
   blackup backup remote set blackup@hub.example.org
   ssh -i ~/.ssh/blackup_restore -o IdentitiesOnly=yes -T blackup@hub.example.org
   ```

   The second command asks whether you trust the hub. Compare the fingerprint with the one of your hub, then type `yes`. The hub itself shows it with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. An error follows, such as "Permission denied". That is normal at this point.

2. In the window, open "Hub & backup". Under "Access to the hub" the address is filled in. If you skipped the first command above, type it under "SSH target of the hub (host, user@host or ssh alias)" and click "Set up".

3. Now the hub has to learn the key of this device. The easiest way is a script. Run it on the computer from which you set up the hub, in the folder with blackup's scripts:

   ```bash
   scripts/hub/allow-restore.sh blackup@hub.example.org --client local          # this computer itself
   scripts/hub/allow-restore.sh blackup@hub.example.org --client you@laptop     # another device, over SSH
   ```

4. Back in the window, click "Try again" if it still says that the hub cannot be reached. Your pools appear under "Backups of your pools".

## Adding the line by hand

If the script cannot reach the device, use "Copy line" in the window and add the line on the hub at the end of the file `/home/blackup/.ssh/authorized_keys`. Leave the lines that are already there: with them you log in to the hub yourself.

The line needs one change first. It begins with `command="blackup remote-serve`. The hub needs the full path there:

```
command="env XDG_RUNTIME_DIR=/run/user/<uid> /home/blackup/.local/bin/blackup remote-serve --device …
```

`id -u` on the hub, as the user `blackup`, shows the number for `<uid>`. Leave the rest of the line as it is.

## Check that it works

```bash
blackup backup status --via-hub
blackup pool versions Documents .
```

The first command shows the hub's backups, the second the earlier states of the pool. In the window, the tab "Earlier versions" now offers earlier days.

## What the device may do

With this key the device can ask for versions, files, messages and backup settings, only for pools it is a member of. It cannot log in to the hub.

"Remove hub access" makes this device stop asking. To lock a device out on the hub's side, see [Look after the hub](look-after-the-hub.md).

## What can go wrong

- **"The hub cannot be reached" stays.** See the reason with `blackup backup status --via-hub`. "Host key verification failed" means that step 1 is missing. "Permission denied" means that the hub does not know the key yet: step 3.
- **"The hub lists no pools for this device."** The device and the hub are in no common pool. Put a pool on the hub: [Set up a hub](set-up-a-hub.md), step 5.
- **"Backup off"** The hub has the pool but makes no backups of it. See [Turn on backups](turn-on-backups.md).
- **"The hub is too old for this feature."** Update the hub, see [Look after the hub](look-after-the-hub.md).
- **It works at home but not on the road.** The hub's SSH must be reachable from where you are.
