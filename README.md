# blackup

*Deutsch: [README.de.md](README.de.md)*

blackup keeps folders the same on your own Linux devices. The files travel
directly from device to device, encrypted, and no cloud stores them. You use
it with a window and an icon next to the clock, or on the command line.

- **Pools:** make a folder a pool, and your other devices join it with an
  invite code. Each device chooses its own place for the folder.
- **Nothing is overwritten silently:** if two devices change the same file,
  both versions stay and you choose.
- **Earlier versions:** bring back changed and deleted files.
- **A hub, if you want one:** a small server that is always on connects
  devices that are never on at the same time, makes encrypted backups with
  [borg](https://www.borgbackup.org) and reports problems by email, to your
  phone (ntfy) or to Uptime Kuma.

![The overview: one file needs a decision, and the table with pools and devices](docs/screenshots/overview.png)

**The guide with short films: [blackup.app](https://blackup.app)**

## Install

You need Linux on a 64-bit PC (x86_64) with systemd, `curl`, and
[Syncthing](https://syncthing.net) 2 or newer, which transfers the files.
Fedora: `sudo dnf install syncthing`. Debian 13 and Ubuntu 24.04 have version 1,
which is too old: [how to get version 2](docs/guide/install.md#1-install-syncthing-2).

```bash
syncthing --version                # must say v2
curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh
bash install.sh                    # without the window: bash install.sh --no-gui
blackup status
```

Then open "blackup" from the menu of your desktop. Step by step, with help if
something goes wrong: [Install](docs/guide/install.md).

## Your first pool

In the window, click "Create pool", enter a name and a folder, and copy the
invite code. On the second device, click "Join pool" and paste it. The same
on the command line:

```bash
blackup pool create Documents --path ~/Documents   # first device, prints the code
blackup pool join - --path ~/Documents             # second device, asks for the code
blackup pool close Documents                       # when all devices are in
```

Whoever has the code can join while the pool is open, so send it privately.
Joining deletes nothing, but merges both folders. Without a hub that makes
backups, blackup is not a backup. Please read
[What happens to your files](docs/guide/your-files.md) before you share what matters.

## Documentation

| You want to | Read |
|---|---|
| start | [How it works](docs/guide/how-it-works.md) → [Install](docs/guide/install.md) → [Your first pool](docs/guide/first-pool.md) → [Add a second device](docs/guide/second-device.md) |
| use it every day | [Overview](docs/guide/overview.md), [tray icon](docs/guide/tray-icon.md), [conflicts](docs/guide/conflicts.md), [pause](docs/guide/pause.md), [activity](docs/guide/activity.md), [ignored files](docs/guide/ignored-files.md), [devices in a pool](docs/guide/pool-devices.md), [settings](docs/guide/device-settings.md), [updates](docs/guide/updates.md) |
| get files back | [Find a deleted file](docs/guide/deleted-file.md), [an older version](docs/guide/older-version.md), [an earlier day](docs/guide/earlier-day.md), [all details](docs/backup.md#6-versions-and-restore) |
| run a hub with backups | [Do I need a hub?](docs/guide/need-a-hub.md) → [Set up a hub](docs/guide/set-up-a-hub.md) → [Turn on backups](docs/guide/turn-on-backups.md) → [Connect a device](docs/guide/connect-to-hub.md); in full: [hub](docs/hub.md), [backup and alarms](docs/backup.md) |
| fix a problem | [Start here when something is wrong](docs/guide/something-is-wrong.md) |
| look something up | [Commands](docs/guide/commands.md), [files and folders](docs/guide/files-and-folders.md), [the window in full](docs/gui.md), [other ways to install](docs/guide/other-ways-to-install.md), [configuration](docs/guide/configuration.md), [go back or uninstall](docs/guide/go-back-or-uninstall.md), [operation and troubleshooting](docs/operation.md) |
| work on the code | [Development](docs/development.md), [architecture](docs/architecture.md) |

## License

[MIT](LICENSE). blackup starts Syncthing and borg as separate programs; they
keep their own licenses.
