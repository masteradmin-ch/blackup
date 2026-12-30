# Start here when something is wrong

*Deutsch: [something-is-wrong.de.md](something-is-wrong.de.md)*

You need this when blackup shows a message, a colour or a word you do not understand, or when files do not arrive. Find what you see, and follow the link.

Your files stay where they are. When blackup is unsure, it stops syncing rather than change something. So there is usually no hurry. The exception: if a file was deleted or overwritten by mistake, [bring it back](deleted-file.md) soon. Without a hub that makes backups, the old content is kept for only 7 days.

## First look

1. Open the window. The first line of the overview says how things are, and the list below it says what needs you. "View" or "Choose" leads to the right place.
2. Or in a terminal: `blackup status`. Problems are listed below the table.

## What does the window say?

| You see | Go to |
|---|---|
| "blackup is not running" | [blackup does not start](does-not-start.md) |
| "blackup is still starting" | Wait a minute. If it stays: [blackup does not start](does-not-start.md) |
| "blackup is older than this window" | "Update now" under "Settings", "Updates". See [Updates](updates.md) |
| "Syncing is paused" | Click "Resume". See [Pause](pause.md) |
| "Syncing did not start again after the pause" | [blackup does not start](does-not-start.md) |
| "Offline" at another device | It is off, or [the devices do not find each other](devices-do-not-connect.md) |
| "Joining" for a long time, or "This device was not admitted to …" | [Joining does not finish](joining-does-not-finish.md) |
| "The folder of … has an error", "Something is wrong with …" | [A pool shows an error](pool-error.md) |
| "This device may have been removed from …" | [A pool shows an error](pool-error.md) |
| "… has two versions", "… have several versions" | Nothing is broken, you only have to choose. See [One file, two versions](conflicts.md) |
| "The hub cannot be reached", "No hub is set up" | [Earlier versions are missing](versions-missing.md) |
| "This list is not complete" | [Earlier versions are missing](versions-missing.md) |
| "Failing", "Configuration error", "Needs a look" at a backup | [States and messages](states-and-messages.md#states-of-a-backup) |
| A message under "Messages" | [States and messages](states-and-messages.md#messages) |

## What does the terminal say?

| You see | Go to |
|---|---|
| `blackup daemon is not running` | [blackup does not start](does-not-start.md) |
| `the running daemon is older; restart it` | `systemctl --user restart blackup` |
| `syncing is paused on this device; resume it first` | `blackup resume` |
| `hub not reachable: …` | [Earlier versions are missing](versions-missing.md) |
| `invalid invite code: …`, `this device is already in pool …` | [Joining does not finish](joining-does-not-finish.md) |
| a pool with the state `error` | [A pool shows an error](pool-error.md) |

## There is no message, but …

- **A file does not arrive on the other device.** Check in this order: Is either of the devices paused or offline? Is the file on the list of [files that are not synced](ignored-files.md)? Under "Activity", "Waiting", you see what a device still lacks.
- **A file is gone.** [Find a deleted file](deleted-file.md)
- **A file has the wrong content.** [Get an older version of a file](older-version.md)
- **There is no icon beside the clock.** [Tray icon and window](tray-and-window.md)
- **Syncing is slow.** The devices may be talking through a relay server. See [Devices do not find each other](devices-do-not-connect.md)

## The log

The log is the diary of blackup. It helps when a message says too little.

```bash
journalctl --user -u blackup            # the usual case
less ~/.local/state/blackup/daemon.log  # if blackup runs without systemd
```

You found nothing here? [Report the problem](https://github.com/masteradmin-ch/blackup/issues). Say what you did, what you saw, and which version `blackup version` shows. The page is public: take out file names, addresses and anything else that is private, and never post an invite code.
