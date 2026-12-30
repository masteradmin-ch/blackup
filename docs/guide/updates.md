# Updates

*Deutsch: [updates.de.md](updates.de.md)*

You need this when the overview says "Version … is available". An update takes about a minute and does not touch your files.

[Film: Install an update](https://blackup.app/films/en/update.mp4)

In the film the overview announces a new version. After "Update now" the window shows the steps one by one. At the end it says that the new version is installed, and "Restart window" brings the new window.

## In the window

1. In the overview, click "Update now". The same button is under "Settings", in the part "Updates".
2. Wait. You see the steps, for example "Downloading…" and "Restarting blackup…". You may close the window, the update goes on.
3. When it says "blackup … is installed", click "Restart window". Until then you still see the old window.

Syncing pauses for a moment while blackup restarts. **If the new version does not run, the old one comes back by itself**, and the window tells you why.

blackup looks for a new version once a day. To look now, click "Check now" under "Settings". You can switch the daily check off there with "Look for a new version once a day". blackup asks GitHub, where its versions are published. It sends nothing about your device, but as with every visit to a website, GitHub sees your internet address.

## On the command line

```bash
blackup update                       # asks, then installs the latest version
blackup update --yes                 # does not ask
blackup update --check               # only looks
blackup update --auto-check off      # switches the daily check off (or: on)
blackup version                      # which version is installed?
```

## Several devices

Update one after the other. Devices with different versions go on syncing with each other in the meantime. If you have a hub, update it **first**. It is updated in another way: [Update several devices](update-several-devices.md).

Syncthing is a program of its own. blackup does not update it. It gets its updates together with the rest of your system, for example with `sudo dnf upgrade` or `sudo apt-get upgrade`.

## What can go wrong

- **"The update did not work".** The reason stands below it. Often the internet connection was interrupted. Click "Try again".
- **"This installation is updated with …".** This blackup was set up in another way, for example as a hub. The window says how to update it.
- **The computer switched off in the middle of the update.** Run `blackup update` once more. It finishes the update or goes back to the old version.
- **"blackup is older than this window"**, or `the running daemon is older; restart it`. The new files are there, but the old program is still running. Log out and in again, or run `systemctl --user restart blackup`.
- **You want to go back to an older version.** There is no button for this. See [Go back or uninstall](go-back-or-uninstall.md).
- **You have a version older than 0.6.** It has no "Update now". Run the [install script](install.md#2-install-blackup) again. Pools and settings stay.
