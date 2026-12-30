# Pause

*Deutsch: [pause.de.md](pause.de.md)*

You need this when syncing should stop for a while, for example to save battery on the road or to keep a mobile connection free.

[Film: Pause for an hour and go on](https://blackup.app/films/en/pause.mp4)

In the film "Pause" is clicked at the bottom left and "For 1 hour" is chosen. The box at the top now says until when syncing is paused. A click on "Resume" ends the pause early, and soon "Everything is fine" is back.

## In the window

1. Click "Pause" at the bottom left. The menu of the [tray icon](tray-icon.md) has it, too.
2. Choose how long: "For 1 hour", "Until tomorrow morning" (6 o'clock) or "Until I resume".
3. To end the pause early, click "Resume" in the same place.

The pause applies to all pools of **this device**, in both directions. You go on working with your files as usual. What changes in the meantime, here or on the other devices, is transferred afterwards.

The pause also survives a restart of the computer.

## On the command line

```bash
blackup pause                  # until you resume
blackup pause --for 1h         # or 90m, 8h
blackup pause --until 18:00    # until this time, today or tomorrow
blackup resume
```

## What does not work while paused

Everything that needs the other devices: creating or joining a pool, inviting or removing a device, choosing a version of a file with a conflict, renaming the device. The window then says "Syncing is paused" and offers "Resume".

Looking around, bringing back earlier versions and most settings still work. The complete list: [Pausing](../operation.md#61-what-is-refused-while-paused).

The other devices are not told that you paused. For them this device is simply offline. Among themselves they go on syncing.

## What can go wrong

- **You forgot the pause.** After 24 hours a message reminds you. Until then, only this device is behind.
- **Afterwards a file has two versions.** You changed it during the pause, and another device did, too. See [One file, two versions](conflicts.md).
- **"Syncing did not start again after the pause".** blackup keeps trying by itself. Click "Try again". If it stays like this, restart the computer. More: [If Syncthing does not start again](../operation.md#64-if-syncthing-does-not-start-again).
- **You cannot find the button.** It is there only while blackup is running.
