# Settings of this device

*Deutsch: [device-settings.de.md](device-settings.de.md)*

You need this when you want to change the name of this device, the language or colours of the window, or what blackup tells you about.

All of this is under "Settings" on the left. The settings apply to this device only. The settings of a single pool are on the page of the pool, in the tab "Settings".

## Rename the device

The other devices show this name. At first it is the name of the computer.

[Film: Rename a device](https://blackup.app/films/en/rename-device.mp4)

In the film `travel-laptop` is typed as the new name. After "Rename" the window says "Renamed in all pools."

1. Click "Settings" on the left.
2. Under "This device", change the "Device name".
3. Click "Rename".

## Language and colours

[Film: Change language and theme](https://blackup.app/films/en/language-theme.mp4)

In the film "Dark" is chosen, and the window turns dark at once. Then the language is changed to "Deutsch", and all texts are German.

Under "Appearance" you choose:

- "Language": "System language", "English" or "Deutsch". The menu of the [tray icon](tray-icon.md) changes, too. Some error messages stay English.
- "Theme": "System", "Light" or "Dark".

Both take effect at once.

## Start and notifications

Each switch is saved at once:

- "Start when you log in, without opening the window": the tray icon appears by itself. Your files are synced even if you switch this off.
- "Notify about new alarms": a message on the desktop when something is wrong.
- "Notify about new conflicts": a message when a [file has two versions](conflicts.md).

Messages by email or to your phone are set up in another place: [Get told when something is wrong](alerts.md).

## The other parts of the page

- **"Fixed addresses"**: only for a device that the others cannot find by themselves, for example a server with a fixed address on the internet. Write one per line, for example `tcp://203.0.113.5:22000`, and click "Save addresses". Most people leave this empty.
- **"Device ID"**: a long text by which the devices recognise each other. You do not need it in daily use.
- **"Updates"**: see [Updates](updates.md).
- **"Traffic"**: how much this device has received from each other device and sent to it: today, in the last 7 days and in total.
- **"Advanced"**: where the program `blackup` lies. Change this only if you installed it in an unusual place.

## On the command line

```bash
blackup device name                      # show the name
blackup device name travel-laptop        # change it
blackup device addresses                 # show the fixed addresses
blackup device addresses set tcp://203.0.113.5:22000
blackup device addresses clear
blackup stats                            # traffic
```

Language, colours, notifications and the start of the icon can only be set in the window. More settings are in a file: [config.json and environment](configuration.md).

## What can go wrong

- **Renaming is refused.** While syncing is paused, or right after joining a pool, blackup cannot tell the others the new name. Resume, or try again a little later.
- **The other devices still show the old name.** They learn the new one the next time they are connected.
- **A new name does not change the name of your computer.** It is used only in blackup.
