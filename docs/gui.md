# blackup GUI

*Deutsch: [gui.de.md](gui.de.md)*

The GUI shows whether your pools are in sync and lets you create and join
pools without the command line. It is a client of the local `blackup daemon`,
exactly like the CLI: everything it does, the CLI can do too, and the daemon
checks every input.

## Install and update

On each device, one after another:

    scripts/install.sh                 # latest release, daemon + GUI
    scripts/install.sh --version v0.5.2

| Option | Effect |
|---|---|
| `--version vX.Y.Z` | install this release instead of the latest one |
| `--no-gui` | daemon and CLI only (headless client) |
| `--no-service` | do not touch the systemd user unit or the running daemon |
| `--from DIR` | take the release files (including `SHA256SUMS`) from DIR instead of downloading them, e.g. offline |
| `--prefix DIR` | install below DIR instead of `~/.local`; a test install: menu entry and icon go below `DIR/share`, unit and daemon are left alone |

The hub is installed and updated with `scripts/hub/setup.sh`, never with
`install.sh` (see [hub.md](hub.md)).

The script downloads the release with `gh` (which
must be logged in; not needed with `--from`), checks every file against
`SHA256SUMS` (this guards against corrupt or partial downloads, not against a
compromised release, since the checksums come from the same release) and
installs into `~/.local`. It needs no root.

| File | What |
|---|---|
| `~/.local/bin/blackup` | daemon and CLI |
| `~/.local/bin/blackup-gui` | the GUI (an AppImage: one file, no root needed) |
| `~/.local/share/applications/blackup-gui.desktop` | menu entry "blackup" |
| `~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png` | icon of the menu entry |
| `~/.config/systemd/user/blackup.service` | daemon unit (only where systemd runs) |

Where a systemd user session runs, the script writes the unit, enables it
on the first install (an update leaves a unit you disabled disabled) and
restarts the daemon (if that fails, it points to
`journalctl --user -u blackup`). Without one (for example in a container) it
prints a command that restarts the daemon by hand; "Start daemon" in the GUI
does the same.

**Updating** means running the script again. It replaces every file
atomically (a running daemon keeps the old binary until it restarts),
rewrites the unit and restarts the daemon. Devices may run different versions
for a while. A GUI that is newer than its daemon says "The daemon is too old
for this GUI" instead of failing. The order (hub first, then the clients),
running without systemd and uninstalling are described in
[operation.md](operation.md).

Without FUSE (for example in a container) the menu entry starts the AppImage
with `APPIMAGE_EXTRACT_AND_RUN=1`; it then unpacks itself to a temporary
folder on every start, which takes a few seconds.

## Tray

The tray icon has four states:

| Icon | Meaning |
|---|---|
| green | everything in sync |
| blue | at least one pool is transferring |
| orange | needs attention: an unacknowledged alarm, a file changed on two devices, a folder error or a pool that did not admit this device |
| grey | the daemon is not running |

The tooltip lists the problems. The menu opens the window, jumps to a pool,
starts the daemon (when it is down) and quits the GUI. Closing the window
only hides it.

New alarms and new conflicts (per file) appear as desktop notifications, each
once. Invite codes never appear in notifications.

## Window

- **Overview:** overall state, problems, all pools with their state and
  members.
- **Pool:** folder, members with their sync state ("Up to date", or how much
  is missing), last seen, conflicts, "Invite a device".
- **Create pool:** name and folder; afterwards the invite code is shown.
- **Join pool:** paste the invite code; target folder and local name are
  optional.
- **Invite:** shows the code. "Copy code" puts it on the clipboard and clears
  the clipboard again after 60 seconds if it still holds the code.

### Pool settings

Reached from the pool page ("Settings").

- **Ignored files and folders:** one Syncthing ignore pattern per line (for
  example `node_modules` or `*.tmp`). Ignored files are neither sent nor
  received.
- **Keep local versions:** how many days replaced and deleted files stay in
  the local version store.
- **New members:** open or close the pool. A closed pool rejects new devices
  even with a valid invite code.
- **Members:** remove another member (its files stay on that device).
- **Leave pool:** this device stops syncing the pool; the folder and its
  files stay here and nothing is deleted on other devices.

### Activity

Reached from the pool page ("Activity"), with four tabs.

- **Changes:** the history of the pool, filterable by path prefix and device.
- **Waiting:** what a member still needs (items and bytes), per member.
- **Statistics:** changes per day for the last 7 days, split into local
  changes and changes from others.
- **Pool events:** the pool's event log, including events that had no effect
  and why.

### Conflicts

The pool page has one entry per file that was changed on two devices at the
same time. It shows the version that is **in use now** (with the device it comes
from, as long as that is certain) and the **other version**, each with its date
and size. A file can have several other versions, for example after three devices
changed it. Choosing a version needs blackup 0.5 or newer on this device.

- **Keep the one in use:** the file stays as it is, the other versions are put
  away.
- **Use the version of …:** that version takes the file's place, the one in use
  before and any further versions are put away.
- **Deleted on one device, changed on another:** "Leave it deleted" or "Bring back
  the version of …".
- **Show differences:** for text files the lines that differ. It also says when
  both versions are identical. Binary files and files over 1 MiB or 50,000 lines
  show no differences.
- **Several files at once:** "Keep the one in use for all" acts on the files the
  folder filter shows (it matches the start of the path), never on hidden ones.
  With files selected you can also use the other version for them; files with
  several other versions are left out of that.
- **Git's own files:** for `.git/index` keeping the one in use is recommended. For
  other files below `.git` there is no recommendation, since a wrong choice can hide
  commits; the actions for several files leave them out. If the Git settings that
  prevent most of these conflicts are missing, a button sets them on this device
  (see [operation.md](operation.md) §5.6).
- **Nothing happens without a confirmation**, which says in one sentence what will
  change. Afterwards a line says for how many files it was done. A file that could
  not be done stays in the list with the reason (for example, changed since it was
  listed).
- **What you do not use is kept** in the pool's `.stversions` folder, as long as the
  pool keeps versions (default 7 days). "Versions and restore" below lists it with
  the file; another version put away there is marked "other version …" and comes
  back next to the file.
- **Not listed:** versions of Syncthing's own files (such as
  `.stignore.sync-conflict-…`) and files Syncthing is still downloading.

### Versions and restore

Lists earlier versions of a file or folder (an empty path means the whole
pool), from this device and from the hub. When the hub is asked this can take
a while. "Restore" writes a version into a new folder (nothing is
overwritten) or, after a confirmation, in place. In place, blackup first keeps
the current state as an earlier version "on this device" (a `local:` version in
the pool's `.stversions` folder, kept as long as the pool keeps local
versions), so it can be restored again. The result shows the restored files,
folders and size, and what was skipped.

### Traffic

Bytes received and sent per device: today, the last 7 days and in total.

### Backup

- **Backups made by this device:** state, last backup and number of archives.
  These are changed on the device with `blackup backup`.
- **Backups on the hub:** the same for the hub's Borg backups. The hub's
  settings can be changed here within the limits the hub allows: wait after
  the last change, longest interval, how many daily, weekly and monthly
  backups to keep, and the shrink guard. Each field shows the allowed
  minimum or maximum, and values outside it are refused before anything is
  sent. Limits themselves can only be changed on the hub
  (`blackup backup remote-settings allow`). Without hub access the view
  points to the Device view.

### Notifications

- **Active alarms:** acknowledge one alarm or all of them. Alarms of the hub
  are listed too, marked "hub".
- **History:** resolved and acknowledged alarms.
- **Channels:** ntfy, e-mail and the Kuma push monitor, each with its
  settings and a "Send test" button, plus the general settings (when an
  alarm is raised, the disk warning threshold, the reminder interval).
  Secrets live in files on disk. Fields that hold a secret stay empty and
  keep their value when left empty.

### Device

- **Device name:** renames this device in all pools. While a pool's control
  folder is not synced yet the daemon refuses, and the window shows its text.
- **Fixed addresses:** one per line, for a device that others cannot find
  themselves (for example a server with a fixed IP). The window shows per
  pool whether the addresses are announced yet.
- **Hub access:** enter the SSH target of the hub and press "Set up". The
  window then shows the restore key and the line for the hub's
  `authorized_keys`, each with a copy button. Add the line on the hub with
  `scripts/hub/allow-restore.sh` (docs/hub.md section 8.2). "Remove hub
  access" asks for confirmation and only stops this device from asking the
  hub.

### Updates

When a newer release exists, the overview says "Version … is available", and there
is one notification per version. **Update now** downloads it, checks it, replaces the
daemon and the GUI and restarts the daemon; the progress is shown, and closing the
window does not stop it. If the new version does not run, the old one comes back and
the reason is shown. Your files are not touched. Afterwards **Restart window** starts
the new GUI; it never restarts by itself.

"Settings" has **Check now** and the switch for the daily check. It asks GitHub for the
latest release and sends nothing about the device. An installation that is maintained
another way (the hub) shows how instead of the button. A device with
hub access also shows the hub's version under "This device", and how to update an
older hub. Details and the command line: [operation.md](operation.md) §2.1. Needs blackup 0.6 on this device.

### GUI settings and language

- **Language:** "System language" or one of the included languages. The
  change applies at once, is saved to `gui.json` and also changes the tray
  menu.
- **blackup program:** absolute path of the `blackup` binary the GUI starts
  and talks to.
- **Autostart and notifications:** start with the desktop (tray only), and
  desktop notifications for new alarms and new conflicts. They take
  effect when saved.
- **Versions:** the GUI, the daemon and the API level (a dash while the
  daemon is not running).

When the daemon is not running, a banner offers "Start daemon": with a
systemd user unit the GUI runs `systemctl --user start blackup`, otherwise it
starts `blackup daemon` in the background (log in
`~/.local/state/blackup/daemon.log`). Where a systemd user manager runs, that
daemon gets a scope of its own (`systemd-run --user --scope`), so it keeps
running when the GUI quits or the desktop stops the GUI's own service;
without systemd (the container) it is a detached process in its own session.
The program path can be changed in the banner.

## Start with the desktop

On its first start the GUI creates `~/.config/autostart/blackup-gui.desktop`,
which starts it at login with only the tray icon (`--hidden`).

## Language

The GUI follows the system language (English and German are included) and
falls back to English. Messages that come from the daemon stay English, as in
the CLI.

## Files

| File | Content |
|---|---|
| `~/.config/blackup/gui.json` | GUI settings (program path, autostart, notifications, language) |
| `~/.local/state/blackup/gui-state.json` | which alarms and conflicts were already notified |

With `BLACKUP_HOME` set (test instances) both files and the autostart entry
live under `$BLACKUP_HOME/gui/` instead.

## Desktop end-to-end suite

`make gui-desktop-e2e` tests the packaged AppImage on a virtual desktop
against real daemons and a real hub. It is developer material and is
described in [development.md](development.md): prerequisites, how to get the
AppImage from CI, variables, scenarios, results and limits.

## Troubleshooting

- **No tray icon on GNOME:** GNOME needs the "AppIndicator and KStatusNotifierItem
  Support" extension. KDE Plasma and XFCE show it out of the box.
- **"The daemon is too old":** update the daemon with `scripts/install.sh`
  on that device.
- **AppImage does not start:** run it from a terminal to see the error; in
  containers try `APPIMAGE_EXTRACT_AND_RUN=1 ~/.local/bin/blackup-gui`.
- **Grey tray icon although the daemon runs:** the GUI finds the daemon's
  socket `blackup.sock` in `$XDG_RUNTIME_DIR`, `/run/user/<uid>` or the state
  folder, whichever answers ([operation.md, 3.3](operation.md#33-environment-variables));
  with `BLACKUP_HOME` set only in that folder. Start the GUI and the daemon
  as the same user with the same `BLACKUP_HOME`.

Problems with the daemon or with syncing itself (logs, a daemon that does
not start, conflicts, a pool that is held) and removing blackup again are
covered in [operation.md](operation.md).
