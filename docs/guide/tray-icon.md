# The tray icon

*Deutsch: [tray-icon.de.md](tray-icon.de.md)*

You need this when you want to see at a glance whether everything is in sync, without opening the window. The tray is the corner of your desktop bar with the small icons, often next to the clock.

There is no film here, because each desktop draws its bar differently.

The icon is the letter b from the blackup logo, with a small bar next to it. The colour of this bar shows how things are:

| Colour | Meaning |
|---|---|
| green | everything is fine |
| blue | files are being transferred, or syncing starts again after a pause |
| orange | something needs you; open the window to see what |
| grey | paused, or blackup is not running |

## In the menu

1. Click the icon. On some desktops it is the right mouse button.
2. The first line says in words how things are, for example "Everything is fine".
3. Choose what you want to do:

| Entry | What it does |
|---|---|
| "Open blackup" | opens the window with [the overview](overview.md) |
| "Pools" | lists your pools with their state; a click opens the page of the pool |
| "Pause" | stops syncing for a while, see [Pause](pause.md) |
| "Resume" | ends the pause; only there while paused |
| "Start blackup" | only there when blackup is not running |
| "Quit" | closes the window and removes the icon |

**"Quit" does not stop syncing.** It ends only the window and the icon. The part in the background goes on working. To stop syncing, choose "Pause".

If you close the window with its X, the icon stays.

## Notifications

blackup shows a message on your desktop when something new needs you: an alarm, or a file with two versions. Each one appears once. A new version of blackup is announced once, too. You can switch the messages about alarms and files off: [Settings of this device](device-settings.md).

## Start with your computer

The icon comes by itself when you log in. You can change that in the window: "Settings", then "Start when you log in, without opening the window". Even without the icon your files are synced.

## On the command line

There is no icon there. `blackup status` tells you the same, see [The overview](overview.md).

## What can go wrong

- **No icon on GNOME** (the standard desktop of Fedora and Debian, for example). GNOME shows such icons only with the extension "AppIndicator and KStatusNotifierItem Support". KDE Plasma and XFCE need nothing extra. Without the icon you open blackup from the menu of your desktop.
- **The icon is grey although you did not pause.** blackup is not running. Choose "Start blackup" in the menu.
- **The icon stays grey although blackup is running.** See [Tray icon and window](tray-and-window.md).
