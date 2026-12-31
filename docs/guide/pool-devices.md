# Devices in a pool

*Deutsch: [pool-devices.de.md](pool-devices.de.md)*

You need this when a device should join, was lost or sold, or no longer needs a pool.

You see the devices of a pool on its page, in the tab "Devices". Each has a line with its state, and with the time it was last seen if it is offline. All devices have the same rights. So any of them can remove another.

## Let another device join

Open the pool. If it says "Closed for new devices" at the top, go to the tab "Settings" and click "Open pool". Then follow [Add a second device](second-device.md). Close the pool again afterwards.

## Remove a device

You need this if a device was lost or stolen, or if you no longer have it.

[Film: Remove a lost device](https://blackup.app/films/en/remove-device.mp4)

In the film `desktop` is removed from the pool. After "Remove" the window asks, and "Remove device" confirms. Then the device is gone from the list.

1. Open the pool on any other device and choose the tab "Settings".
2. Under "Remove a device", click "Remove" next to the device.
3. Read the question and click "Remove device".
4. Repeat this for each pool the device was in.

What happens then:

- The device no longer gets anything from this pool and can no longer send anything to it.
- **Its files stay on it.** blackup cannot delete anything on a lost device. If it is not encrypted, the finder can read the files.
- The invite code changes, and the old one no longer works. Whoever wants to join needs the new one.
- If the device could restore from a hub, take that right away, too: [Withdrawing access](../hub.md#84-withdrawing-access).

## Leave a pool

You need this if this device should no longer sync a pool. The others go on without it.

[Film: Leave a pool](https://blackup.app/films/en/leave-pool.mp4)

In the film "Leave pool" is clicked in the settings of a pool. The window asks, "Leave" confirms, and it says "This device left the pool."

1. Open the pool and choose the tab "Settings".
2. At the bottom, click "Leave pool".
3. Read the question and click "Leave".

The folder and its files stay here, and nothing is deleted on the other devices. From now on the folder is an ordinary one again. If you no longer need it, you can delete it. That no longer affects the others. [Ignored files that were moved aside](ignored-files.md#where-the-files-are-and-for-how-long) also stay, in the hidden folder `.stversions/.blackup-ignored`, but the hint about them goes and blackup no longer deletes them. Before you do:

- Wait until the window says "This device left the pool."
- Make sure that another device really has everything. **Look at this before you leave:** in the overview, another device must be "Up to date" in this pool. Otherwise your newest changes exist only here.

If you were the last device, the pool is gone, and this folder is the only one left. The files stay in it.

You can come back at any time with the invite code. The two folders are then [merged](your-files.md#when-you-join-with-a-folder-that-is-not-empty).

## On the command line

```bash
blackup pool show Documents              # the devices and their state
blackup pool open Documents              # let new devices in
blackup pool close Documents             # keep them out
blackup pool remove Documents desktop
blackup pool leave Documents
```

`remove` and `leave` ask first when you type them in a terminal. Answer `y` to go on; anything else, also just Enter, changes nothing. With `--yes` they do not ask, for example in a script. Without a terminal and with `--json` they never ask.

## What can go wrong

- **The removed device shows "Removed" or "Possibly removed".** That is right. "Possibly" means that another device reported it and it is not certain yet. The entry there goes away with "Leave pool".
- **You removed the wrong device.** Leave the pool on that device and join again with the new code.
- **"Leaving" stays for a while.** This device still wants to tell another one that it is leaving. This ends when one is reachable, after 7 days at the latest.
- **A device you no longer use stays in the list.** Remove it. Otherwise it is shown as "Offline" forever.
