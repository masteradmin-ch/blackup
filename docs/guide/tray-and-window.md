# Tray icon and window

*Deutsch: [tray-and-window.de.md](tray-and-window.de.md)*

You need this when the icon beside the clock is missing or grey, or the window does not open.

The window and the icon only show what blackup is doing. If they do not work, syncing goes on. `blackup status` in a terminal tells you how things are.

## The icon is missing

- **On GNOME** (the usual desktop of Ubuntu, Fedora and Debian): GNOME shows such icons only with an extension. Install "AppIndicator and KStatusNotifierItem Support", then log out and in again. On Ubuntu it is usually there already.
- **On KDE Plasma and XFCE** the icon appears by itself. Look among the hidden icons, behind the little arrow beside the clock.
- **The window was quit.** "Quit" in the menu of the icon ends window and icon. Open "blackup" from the menu of your desktop.
- **It is gone after every login.** In the window: "Settings", turn on "Start when you log in, without opening the window".

Closing the window does not quit it. It goes on as an icon.

## The icon is grey

Grey means: paused, not running, or not known yet.

1. Click the icon. The first line of the menu says which it is.
2. If it is paused, resume. See [Pause](pause.md).
3. If blackup is not running, start it. See [blackup does not start](does-not-start.md).
4. If `blackup status` works in a terminal and the icon stays grey, the window is looking in the wrong place. Window and blackup must run as the same user, and with the same `BLACKUP_HOME` if you have set it.

What the other colours mean: [The tray icon](tray-icon.md).

## The window does not open

Start it from a terminal and read what it says:

```bash
~/.local/bin/blackup-gui
```

| What you see | What to do |
|---|---|
| Something about `fuse` or mounting | The window is an AppImage, a program in a single file, and needs help to unpack itself: `APPIMAGE_EXTRACT_AND_RUN=1 ~/.local/bin/blackup-gui` |
| `No such file or directory` | The window is not installed. Run the installation again without `--no-gui`, see [Install](install.md). |
| `Permission denied` | `chmod +x ~/.local/bin/blackup-gui` |
| Lines with `Gtk-Message` | They are harmless. |

## "blackup is older than this window"

The window was updated but blackup itself was not. Open "Settings", "Updates" and click "Update now", or run `blackup update`. See [Updates](updates.md).

After an update the window itself may still be the old one. "Restart window" changes that.
