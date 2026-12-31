# blackup GUI

*Deutsch: [gui.de.md](gui.de.md)*

The GUI shows whether your pools are in sync and lets you create and join
pools without the command line. It is a client of the local `blackup daemon`,
exactly like the CLI, and the daemon checks every input. What it does with pools,
versions, backups and messages, the CLI can do too. Only what concerns the window itself
is set there: language, theme, device icons, desktop notifications and starting at login.

## Install and update

On each device, one after another:

    scripts/install.sh                 # latest release, daemon + GUI
    scripts/install.sh --version v0.8.0

| Option | Effect |
|---|---|
| `--version vX.Y.Z` | install this release instead of the latest one |
| `--no-gui` | daemon and CLI only (headless client) |
| `--no-service` | do not touch the systemd user unit or the running daemon |
| `--from DIR` | take the release files (including `SHA256SUMS`) from DIR instead of downloading them, e.g. offline |
| `--prefix DIR` | install below DIR instead of `~/.local`; a test install: menu entry and icon go below `DIR/share`, unit and daemon are left alone |

The hub is installed and updated with `scripts/hub/setup.sh`, never with
`install.sh` (see [hub.md](hub.md)).

The script downloads the release with `curl` (no login
needed; not used with `--from`), checks every file against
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
prints a command that restarts the daemon by hand; "Start blackup" in the GUI
does the same.

**Updating** is done with "Update now" under "Settings", "Updates", or with
`blackup update` ([Updates](#updates)). Running the script again does the same: it
replaces every file atomically (a running daemon keeps the old binary until it
restarts), rewrites the unit and restarts the daemon. Devices may run different versions
for a while. A GUI that is newer than its daemon says "blackup is older than
this window" instead of failing. The order (hub first, then the clients),
running without systemd and uninstalling are described in
[operation.md](operation.md).

Without FUSE (for example in a container) the menu entry starts the AppImage
with `APPIMAGE_EXTRACT_AND_RUN=1`; it then unpacks itself to a temporary
folder on every start, which takes a few seconds.

## Tray

The tray icon is the b of the logo; the colour of its cursor shows the state:

| Icon | Meaning |
|---|---|
| green | everything is fine |
| blue | at least one pool is transferring, or syncing starts again after a pause |
| orange | something needs you: an unacknowledged alarm of this device or of the hub, a file changed on two devices, a folder error, a pool that did not admit this device or may have removed it, or syncing that did not start again after a pause |
| grey | paused, blackup is not running, or its state is not known yet |

The tooltip lists the problems. The menu says in its first line how things are:
"Not running" when blackup is not running, otherwise the same words as the
overview. It also opens the window, jumps to a pool, pauses and resumes,
starts blackup (when it is not running) and quits the GUI. Closing the window
only hides it.

New alarms and new conflicts (per file) appear as desktop notifications, each
once. Invite codes never appear in notifications.

## Window

On the left is the sidebar: the pages, a number next to "Messages" while there is
something you have not acknowledged, your pools with their state, and
"Pause" at the bottom. The cursor of
the logo blinks while something is transferred and nothing needs you.

### Overview

![The overview: one thing needs you, and the board with pools and devices](screenshots/overview.png)

- **The box on top** says in one sentence how things are: "Everything is fine",
  "Transferring", "Paused until …", or how many things need you.
- **What needs you** is listed below it, each with a button that leads to where it is
  solved: a file with two versions, an alarm nobody has acknowledged (also one of the
  hub), a folder with an error, a pool that did not admit this device or may have
  removed it, with the likely reason and what to do.
- **The board** has a row for each pool and a column for each device, this one first:
  "Up to date", the percentage while it is receiving, "Offline" (with the number of
  missing files, if there are any), "Paused" (this device) or "Unknown". For another
  device that is not up to date it also says when it last was, or when it was last seen,
  if that is known and this device is not paused. A dash means that the device is not in the pool.
- **The icons** of the devices are guessed. Click one to choose laptop, desktop or
  server; this device only remembers it for itself.

### Pause

![The overview while paused: this device is paused, the others are unknown](screenshots/paused.png)

"Pause" at the bottom of the sidebar, or in the tray menu, stops syncing on this device:
all pools, both directions, for example to save battery on the road. Choose "For 1 hour",
"Until tomorrow morning" (6 o'clock) or "Until I resume". Your files stay usable; what
changes meanwhile is synced afterwards. "Resume" takes the place of "Pause" and ends the
pause early.

- **While paused** this device hears nobody: it is "Paused" on the board, the others are
  "Unknown". What needs you stays listed. Right after pausing the overview may still say
  "Transfers are still being stopped."
- **What needs the other devices is refused**, for example creating or joining a pool,
  inviting, or choosing a version of a file with a conflict. The window says "Syncing is
  paused" and offers "Resume" next to it. Looking around, restoring and most settings
  still work.
- **Backups of this device wait** until you resume; those on the hub go on.
- **After resuming** it says "Starting again" for a moment. If syncing does not come back,
  the overview says "Syncing did not start again after the pause" with the reason, and
  "Try again". blackup also keeps trying by itself.
- **Forgotten?** After 24 hours an alarm reminds you.

The button is there from blackup 0.7 on this device. The complete list of what is refused and what
goes on, and the command line: [operation.md, section 6](operation.md#6-pausing).

### Add pool

- **Create a new pool:** name and folder; afterwards the invite code is shown. Tick "This
  folder contains software projects" if that is so: then folders named `build`, `dist` and
  `target` are not synced (from blackup 0.8.1 on this device).
- **Join with a code:** paste the invite code; target folder and local name are
  optional.

A name must not look like a pool ID (exactly 16 characters, only the letters a to z and
the digits 2 to 7); the window then says so and you choose another one. If the pool you
join has such a name, enter a local name. A pool that already has one keeps it, see
[Commands](guide/commands.md#how-to-name-a-pool).

### Pool

![The page of a pool with its tabs and devices](screenshots/pool.png)

The page of a pool shows its folder and state, and has five tabs. "Devices" is the first:
each device with its state ("Up to date", or how much is missing) and, if it is offline,
when it was last seen. "Never seen" only appears when that is certain. The other tabs are described below.

**Invite a device** (once this device is in the pool) shows the code. "Copy code" puts it on the clipboard and clears
the clipboard again after 60 seconds if it still holds the code.

### Conflicts

The tab "Conflicts" has one entry per file that was changed on two devices at the
same time, and shows how many there are. An entry has the version that is **in use now**
(with the device it comes from, as long as that is certain) and the **other version**,
each with its date and size. A file can have several other versions, for example after
three devices changed it. Choosing a version needs blackup 0.5 or newer on this device.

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
  pool keeps versions (default 7 days). The tab "Earlier versions" shows it in the
  history of the file, and the line after your choice links there. Another version that
  was put away is marked "other version …"; "Bring back" puts it next to the file
  under its own name.
- **Not listed:** versions of Syncthing's own files (such as
  `.stignore.sync-conflict-…`) and files Syncthing is still downloading.

### Activity

The tab "Activity" has four parts.

- **Changes:** the history of the pool, filterable by path prefix and device.
- **Waiting:** what a device still needs (items and bytes), per device.
- **Statistics:** changes per day for the last 7 days, split into local
  changes and changes from others.
- **Pool events:** the pool's event log, including events that had no effect
  and why.

### Earlier versions

*Step by step: [Find a deleted file](guide/deleted-file.md),
[Get an older version of a file](guide/older-version.md), [Look at an earlier day](guide/earlier-day.md)*

![Earlier versions: the list of the pool, with a deleted folder and the history of one file](screenshots/versions.png)

The tab "Earlier versions" is a file list of the pool, as it is now or as it was on an
earlier day, with what was deleted. Folders open with a click. It needs blackup 0.8 on
this device; earlier days also need backups of the pool, and a hub that runs 0.8 or
newer (or this device makes the backup itself). If blackup on this device is older, the
tab says so and leads to the updates.

- **Deleted files** are grey, with "Deleted …" and the time as far as it is known
  ("Deleted before …" if only that is certain). "Show deleted" hides them. "Not on
  this device yet" is not deleted: the file has not arrived here.
- **Search the whole pool** finds text in names and folder names, deleted entries
  included while "Show deleted" is on. In an earlier state it searches that state. It
  shows the first 200 hits.
- **History** opens below a row. For a file it lists the versions that are known, with
  time, size and place ("on this device", "on the hub", "in the backup"). For a folder
  it lists the states in which something below it changed; "Look" opens the folder as
  it was then. The first 20 are shown, "Show more" adds the next ones.

Names must not deceive: what cannot be seen in one, also a blank at its end, is shown as
its number, for example `<U+202E>`, and in sentences names have quotation marks.

Right after a start, or after many files were added at once, blackup reads the folder
first: new files show up in the list as they are read.

#### An earlier state

![An earlier state of the whole pool](screenshots/versions-past.png)

A state is the pool at the time of one backup. Choose one with "State: now": days with a
state are bold, below them are the times of that day (the newest 100), and "Now". The
arrows go to the next older or newer state. You are only looking, nothing changes on your
devices, and "Back to now" returns.

#### Getting something back

The history offers, for each earlier version:

- **Copy next to it:** a copy in the same folder, with the time in its name
  (`budget-2026.ods` becomes `budget-2026_2026-12-20_10-41.ods`). Nothing is
  overwritten. The copy is part of the pool, so it goes to all devices and into the
  backup. From 1 GB on, blackup asks first.
- **Reset** (for something deleted: **Bring back**): puts the earlier content in its
  old place, **on all devices**.
- **Save elsewhere…:** choose a folder that is not part of any pool. blackup makes a new
  folder in it, and what you get there is not synced. The message at the end names this
  folder and the path of the file in it. A folder in a pool, also in another one, is
  refused: what is in it goes to all devices of that pool.

In an earlier state, the folder you are in also has "Copy next to it" and "Reset
folder". At the top of the pool they are "Save a copy on this device" and "Reset whole
pool". The copy of the whole pool is not put into a pool: it goes to your Downloads
folder, or to `~/blackup-restore` (the restore folder) if there is no Downloads folder or
it is part of a pool. If the restore folder is part of one, too, no copy is made and the
window says so.

![The question before the whole pool is reset](screenshots/versions-reset.png)

**Reset and bring back always ask first** and say what will happen:

- how many files come back and how many get their old content;
- files that did not exist then **stay**, nothing is deleted;
- files with the same size and time as then count as the same and are not written;
- what cannot be restored, and why;
- what is replaced is kept on this device as an earlier version, for as long as the pool
  keeps versions (default 7 days), shorter if the file changes often. You find it in the
  history of each file. If the pool is set to keep none, the replaced files still go to
  `.stversions` and nothing removes them.

The question also warns if syncing is paused, the pool is not in sync, or there are open
conflicts. In the first half second it takes no click on "Reset", so that a double click
does not answer it.

While it runs, a line at the bottom shows how far it is, with "Cancel". You may leave the
tab or close the window. One restore runs per pool at a time; one that was started in a
terminal counts, too. The result stays until you dismiss it. It says when it finished and
names what was left out. After a cancel or an error, what was already
restored stays; a "Copy next to it" appears complete or not at all.

#### Without the hub

*Step by step: [Without the hub](guide/without-the-hub.md)*

- With a list from an earlier visit, browsing, search and states still work, and a
  notice says how old the list is. Only what is on this device can be brought back;
  the other buttons say "Not possible right now: the hub cannot be reached."
- Without such a list, or with neither a hub nor a backup of its own, you only see what
  this device keeps, and there are no earlier states to choose.
- A hub older than 0.8 sends no list: update it.
- "This list is not complete" means some earlier versions may be missing. Right after an
  update or a restart this is normal; the notice says what to do if it stays.

The command line does the same: [backup.md, section 6](backup.md#6-versions-and-restore).

### Pool settings

The tab "Settings" has:

- **Ignored files:** one Syncthing ignore pattern per line (for
  example `node_modules` or `*.tmp`). Ignored files are neither sent nor
  received. If the list was changed elsewhere while you were typing, saving
  first shows you the new list and changes nothing: take it over with "Use this
  list", or save again to replace it with your text.
- **Earlier versions on this device:** how many days replaced and deleted files
  can be brought back from this device. With 0 none are kept, except what a reset
  replaces and, for 7 days, [ignored files that were moved
  aside](guide/ignored-files.md#where-the-files-are-and-for-how-long).
- **New devices:** open or close the pool. A closed pool rejects new devices
  even with a valid invite code.
- **Remove a device:** remove another device (its files stay on that device).
- **Leave pool:** this device stops syncing the pool; the folder and its
  files stay here and nothing is deleted on other devices.

### Hub & backup

*Step by step: [Connect a device to the hub](guide/connect-to-hub.md),
[When backups run and how long they stay](guide/backup-schedule.md)*

![Hub & backup: the backups of the pools and the access to the hub](screenshots/hub-backup.png)

- **Backups of your pools:** the hub's Borg backups, with state, last backup, number of
  archives and size. "Backup settings" changes them within the limits the hub allows:
  wait after the last change, longest interval, the time from which all backups are
  kept, how many daily, weekly and monthly backups to keep, and the shrink guard. Each field shows the allowed
  minimum or maximum, and values outside it are refused before anything is
  sent. Limits themselves can only be changed on the hub
  (`blackup backup remote-settings allow`).
- **"The hub cannot be reached"** does not mean that a backup failed: the hub makes them
  on its own. The list then shows what the hub said last.
- **This device's own backups:** the same for backups made by this device, if there are
  any. These are changed on the device with `blackup backup`.
- **Access to the hub:** enter the SSH target of the hub and press "Set up". The
  window then shows the restore key and the line for the hub's
  `authorized_keys`, each with a copy button. Add the line on the hub with
  `scripts/hub/allow-restore.sh` ([hub.md](hub.md) section 8.2). Once the hub answers,
  both are folded away; "Show the key for the hub" brings them back. The version of the
  hub is shown here too, and how to update an older hub. "Remove hub
  access" asks for confirmation and only stops this device from asking the
  hub.

### Messages

*Step by step: [Get told when something is wrong](guide/alerts.md),
[States and messages](guide/states-and-messages.md)*

- **Now:** what needs you and has not gone away yet, of this device and of the hub.
  A button leads to where the cause is solved: "Go to Hub & backup", "Go to the pool" or
  "Go to the overview"; there is none if that is not possible in this window, for example
  for a full disk.
  Acknowledge one message or all of them: it stays until its cause is gone, but no longer
  counts or reminds you. Hints ("not seen for a long time") are listed on their own.
  The hint about ignored files that were kept has a button "Open folder", which shows
  them in the file manager. For files kept on the hub there is only the path.
- **Earlier:** what has been resolved.
- **Where messages go:** e-mail, phone (ntfy) and monitor (Uptime Kuma), each with a
  switch that takes effect at once, "Change" for its settings and a "Send test" button,
  and below them when something is reported (when backup failures become an
  alarm, the disk warning threshold, the reminder interval).
  Secrets live in files on disk: enter the path of the file. A field left empty keeps
  its value.

### Settings

- **This device:** the device name, which renames this device in all pools (while a
  pool's control folder is not synced yet blackup refuses, and the window shows its
  text), and fixed addresses, one per line, for a device that others cannot find
  themselves (for example a server with a fixed IP). If there
  are any, the window shows per pool whether they are announced yet.
- **Appearance:** language ("System language" or one of the included languages) and theme
  (like the system, light or dark). Both apply at once; the language also changes the
  tray menu.
- **Start and notifications:** "Start when you log in, without opening the window", and
  desktop notifications for new alarms and new conflicts. Each switch is saved at once.
- **Updates:** see below. The versions of the window and of blackup and the API level are
  listed here too (the last two as a dash while blackup is not running).
- **Traffic:** bytes received and sent per device: today, the last 7 days and in total.
- **Advanced:** absolute path of the `blackup` program the GUI starts and talks to.

### Updates

When a newer release exists, the overview says "Version … is available", and there
is one notification per version. **Update now** downloads it, checks it, replaces the
daemon and the GUI and restarts the daemon; the progress is shown, and closing the
window does not stop it. If the new version does not run, the old one comes back and
the reason is shown. Your files are not touched. Afterwards **Restart window** starts
the new GUI; it never restarts by itself.

"Settings" has **Check now** and the switch for the daily check. It asks GitHub for the
latest release and sends nothing about the device. An installation that is maintained
another way (the hub) shows how instead of the button. Details and the command line:
[operation.md](operation.md) §2.1. Needs blackup 0.6 on this device.

### When blackup is not running

*Step by step: [blackup does not start](guide/does-not-start.md)*

The overview then says "blackup is not running" with the reason and offers "Start
blackup"; the other pages show a banner with the same button. The board keeps the pools,
but their state is "Unknown".

With a systemd user unit the GUI runs `systemctl --user start blackup`, otherwise it
starts `blackup daemon` in the background (log in
`~/.local/state/blackup/daemon.log`). Where a systemd user manager runs, that
daemon gets a scope of its own (`systemd-run --user --scope`), so it keeps
running when the GUI quits or the desktop stops the GUI's own service;
without systemd (the container) it is a detached process in its own session.
The program path can be changed right there.

## Start when you log in

On its first start the GUI creates `~/.config/autostart/blackup-gui.desktop`,
which starts it at login with only the tray icon (`--hidden`).

## Language

The GUI follows the system language (English and German are included) and
falls back to English. The titles of messages are in the language of the window, too.
Details that come from the daemon, such as why a backup failed, stay English, as in the
CLI, and so does every message of a daemon or a hub older than 0.8.1.

## Files

| File | Content |
|---|---|
| `~/.config/blackup/gui.json` | GUI settings (program path, autostart, notifications, language, theme, device icons) |
| `~/.local/state/blackup/gui-state.json` | which alarms and conflicts were already notified |

With `BLACKUP_HOME` set (test instances) both files and the autostart entry
live under `$BLACKUP_HOME/gui/` instead.

## Desktop end-to-end suite

`make gui-desktop-e2e` tests the packaged AppImage on a virtual desktop
against real daemons and a real hub. It is developer material and is
described in [development.md](development.md): prerequisites, how to get the
AppImage from CI, variables, scenarios, results and limits.

## Troubleshooting

*Step by step: [Start here when something is wrong](guide/something-is-wrong.md),
[Tray icon and window](guide/tray-and-window.md)*

- **No tray icon on GNOME:** GNOME needs the "AppIndicator and KStatusNotifierItem
  Support" extension. KDE Plasma and XFCE show it out of the box.
- **"blackup is older than this window":** update blackup on that device with
  "Update now" or `blackup update`; `scripts/install.sh` works too.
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
