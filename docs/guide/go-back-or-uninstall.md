# Go back or uninstall

*Deutsch: [go-back-or-uninstall.de.md](go-back-or-uninstall.de.md)*

You need this when a new version causes trouble, or when you no longer want blackup on a device. In both cases your files stay.

## Go back to an older version

If an update fails, the old version comes back by itself. If the new version runs but you want the older one anyway:

1. If syncing is paused, resume it. Versions before 0.7 do not know the pause.

   ```bash
   blackup resume
   ```

2. Install the version you want. Its number must begin with a `v`:

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh
   bash install.sh --version v0.8.0
   ```

3. Check it with `blackup version` and `blackup status`.

Go back only one version if you can. That the previous version works with the data of the new one is tested before each release. For older ones it is not.

**To a version before 0.6:** first remove the line with `update_check` from `~/.config/blackup/config.json`, or run `blackup update --auto-check on`. Otherwise the old version does not start.

**To a version before 0.8.1:** from then on this device again deletes [ignored files](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it) for good when their folder is deleted elsewhere. What was already moved aside stays until a newer version runs again or you delete it. The hint about it also stays in the list until then, even if you have deleted the files.

**The window reminds you of an update every time?** Switch it off under "Settings" with "Look for a new version once a day".

## Uninstall

### 1. Leave the pools

Then the other devices know that this one no longer belongs to them.

1. In each pool, open the tab "Settings" and click "Leave pool", then "Leave".
2. Wait until the pools are gone from the list on the left. For this, another device of the pool must be on.

On the command line: `blackup pool leave Documents` for each pool, then `blackup pool list`.

If this device can restore from a hub, take that right away on the hub: [Withdrawing access](../hub.md#84-withdrawing-access).

### 2. Remove the program

Choose "Quit" in the menu of the [tray icon](tray-icon.md). Then run in the terminal:

```bash
systemctl --user disable --now blackup
rm -f ~/.local/bin/blackup ~/.local/bin/blackup-gui \
  ~/.config/systemd/user/blackup.service \
  ~/.local/share/applications/blackup-gui.desktop \
  ~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png \
  ~/.config/autostart/blackup-gui.desktop
systemctl --user daemon-reload
```

Without systemd, stop blackup as described in [Other ways to install](other-ways-to-install.md#without-systemd), and delete only the files.

### 3. Remove the settings, if you like

```bash
rm -rf ~/.config/blackup ~/.local/state/blackup
rm -f ~/.ssh/blackup_restore ~/.ssh/blackup_restore.pub
```

This also deletes the identity of this device. If you install blackup again later, it counts as a new device and has to join every pool again. **On a device that makes backups itself, normally the hub, do not do this:** the keys to the backups are there, too. First read [Look after the hub](look-after-the-hub.md).

### What stays

- the pool folders with all files, also the kept versions in `.stversions`
- files you brought back into `~/blackup-restore`
- Syncthing. You remove it like any other program, for example with `sudo dnf remove syncthing` or `sudo apt-get remove syncthing`. Do that only if you do not use it yourself.

## What can go wrong

- **You removed blackup without leaving the pools.** On another device, remove this one: [Devices in a pool](pool-devices.md#remove-a-device).
- **A pool does not disappear from the list.** No other device can be reached. Switch one on. If there is none any more, go on anyway.
- **`unknown field "update_check"` after going back.** See above, "To a version before 0.6".
- **You want to remove a hub.** That is done in another way: [Look after the hub](look-after-the-hub.md).
