# Add a second device

*Deutsch: [second-device.de.md](second-device.de.md)*

You need this when you have a [pool](first-pool.md) on one device and want the same files on another. Install blackup on the new device first, see [Install](install.md). Leave the first device switched on.

[Film: Join a pool on the second device](https://blackup.app/films/en/join.mp4)

The film shows the second device. After "Join pool" the invite code is pasted, and the page of the pool opens. The files arrive, and the state changes to "Up to date".

## In the window

On the new device:

1. In the overview, click "Join pool". If this device already has a pool, click "Add pool" on the left and then "Join with a code".
2. Paste the code into "Invite code". You get it on the first device: open the pool and click "Invite a device".
3. Choose the "Target folder (optional)". If you leave it empty, the pool goes to `~/blackup/Documents`, a folder with the name of the pool.
4. "Local name (optional)" is only needed if this device already has a pool with the same name.
5. Click "Join pool".

The page of the pool opens. First it says "Joining", then "Transferring" with a percentage, at the end "Up to date". The first contact usually takes less than a minute, sometimes a few minutes. How long the files take depends on their size and on your connection.

**Does the folder already contain files?** Then both sides are merged. Nothing is deleted, but you should know what happens. Read [What happens to your files](your-files.md#when-you-join-with-a-folder-that-is-not-empty) first.

## Close the pool when everybody is in

As long as the pool is open, anyone who gets hold of the code can join. So close it once all your devices are in. You can do that on any of them.

[Film: Close the pool for new devices](https://blackup.app/films/en/close-pool.mp4)

In the film the tab "Settings" of the pool is opened. A click on "Close pool" is enough: at the top it now says "Closed for new devices".

1. Open the pool and choose the tab "Settings".
2. Under "New devices", click "Close pool".

Syncing goes on as before. For another device you open the pool again with "Open pool". The code stays the same.

## On the command line

On the new device:

```bash
blackup pool join - --path ~/Documents
blackup pool show Documents
```

After the first command, paste the code and press Enter. The `-` means that blackup asks for the code. So it does not end up in the list of your typed commands. The second command shows the state and all devices.

When all are in, on any device:

```bash
blackup pool close Documents
```

## What can go wrong

- **It stays at "Joining".** No device of the pool can be reached right now. Switch one on and check that blackup is running there and not paused. Joining then finishes by itself. More: [Joining does not finish](joining-does-not-finish.md).
- **"Not admitted".** The pool is closed, or the code is old. A code becomes old when a device is removed from the pool. Open the pool on the first device and wait 10 minutes. If that does not help, leave the pool here and join again with a new code.
- **"exists and is not empty".** You left the target folder empty, and the default folder already contains files. Enter the folder yourself. Then you decide knowingly that both sides are merged.
- **"An invite code starts with BLK1-."** Something else was in the clipboard. It is cleared 60 seconds after you copy the code. Copy it again.
- **"invalid invite code".** The code was not copied completely.
- **Suddenly some files have two versions.** They were different on both devices. See [One file, two versions](conflicts.md).
