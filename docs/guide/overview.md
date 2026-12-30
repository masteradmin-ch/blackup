# The overview

*Deutsch: [overview.de.md](overview.de.md)*

Look here when you want to know whether everything is in sync, or when the icon in your desktop bar has turned orange.

[Film: Read the overview](https://blackup.app/films/en/overview.mp4)

In the film the box at the top says "One thing needs you": the file `offer.md` was changed on two devices. The pointer moves over a row of the table below, which is a pool, and over a column, which is a device. "Choose" then leads to the place where the matter is settled.

## The box at the top

It says in one sentence how things are:

| It says | Meaning |
|---|---|
| "Everything is fine" | nothing to do |
| "Transferring" | files are being sent or received |
| "Paused until …" | you have [paused](pause.md) syncing on this device |
| "One thing needs you" | something is waiting for your decision |
| "No pools yet." | this device is not in any pool: [Your first pool](first-pool.md) |
| "blackup is not running" | click "Start blackup"; if that does not help: [blackup does not start](does-not-start.md) |

If something needs you, it is listed right below. The button next to it ("Choose" or "View") leads to where you settle it. What can be there:

- a file with two versions: [One file, two versions](conflicts.md)
- a message that something is wrong, from this device or from the hub: [Get told when something is wrong](alerts.md)
- a pool folder with an error: [A pool shows an error](pool-error.md)
- a pool that did not admit this device: [Joining does not finish](joining-does-not-finish.md)

If a new version of blackup exists, a line about it stands above the box, see [Updates](updates.md).

## The table

Each row is a pool, each column a device. This device comes first. Where they meet you see how things are:

| It says | Meaning |
|---|---|
| "Up to date" | the device has all files |
| a percentage | the device is still receiving files |
| "Offline" | the device cannot be reached; below it, how many files it is missing and when it was last up to date, if that is known |
| "Paused" | this device is paused |
| "Unknown" | nothing is known right now, for example because this device is paused |
| – | the device is not in this pool |

Click the name of a pool to open its page. It shows the devices, conflicts, activity, earlier versions and settings of this pool.

## Choose another icon for a device

blackup guesses whether a device is a laptop, a desktop or a server. If it guessed wrong, change it.

[Film: Choose an icon for a device](https://blackup.app/films/en/device-icon.mp4)

In the film the icon of the desktop is clicked. A small list opens, "Server" is chosen, and the picture changes. Then it is changed back.

1. In the table, click the icon above the name of the device.
2. Choose "Laptop", "Desktop" or "Server".

Only this device remembers the choice. It changes nothing but the picture.

## On the command line

```bash
blackup status                  # this device and all pools, problems at the end
blackup pool show Documents     # one pool with all its devices
```

`blackup status` prints a table with one line per pool. These columns matter most:

| Column | Meaning |
|---|---|
| `STATUS` | `member` means that this device is in the pool, `joining` that it is waiting to be admitted |
| `STATE` | `idle` means that there is nothing to do, `syncing` that files are arriving |
| `ONLINE` | how many other devices can be reached right now |
| `SYNCED` | how much of the pool this device has |
| `UP-TO-DATE` | how many of the other devices have everything; `1/2` means one of two |

Choosing an icon is only possible in the window.

## What can go wrong

- **A device stays "Offline", although it is on.** Is blackup running there? Is it paused? Then: [Devices do not find each other](devices-do-not-connect.md).
- **"Up to date", but a file is missing.** It may be on the list of [files that are not synced](ignored-files.md), or the other device has not sent it yet: [What happened, what is missing](activity.md).
- **A percentage does not move.** Look at what is still waiting: [What happened, what is missing](activity.md).
- **"blackup is older than this window".** Only half of an update was installed. Run the [install script](install.md) again.
