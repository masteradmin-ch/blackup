# What happened, what is missing

*Deutsch: [activity.de.md](activity.de.md)*

You need this when you want to know which device changed or deleted a file, or why a device is not up to date yet.

## Who changed a file?

[Film: Who changed it?](https://blackup.app/films/en/activity-who.mp4)

In the film `Invoices/` is typed into "Path starts with". After a click on "Filter" only the changes in this folder are listed, each with the device and the time.

1. Open the pool and choose the tab "Activity". You see "Changes", the newest first.
2. To search, type the beginning of the path into "Path starts with", for example `Invoices/`. Upper and lower case matter.
3. To see only one device, type its name into "Device (name or ID)".
4. Click "Filter".

Each line shows the file, what happened to it ("changed", "deleted", "conflict" or "conflict resolved"), the device and the time. "here" is this device.

This list is written by each device for itself. It begins when the device joined the pool, and entries stay for 30 days. The list tells you what happened, but it does not keep the contents. For those see [Find a deleted file](deleted-file.md).

## What is still missing?

[Film: What is still missing?](https://blackup.app/films/en/activity-waiting.mp4)

In the film the pool Photos is still being transferred. Under "Waiting" the device `desktop` is chosen. The list shows which photos it does not have yet, and how much is still to go.

1. Open the pool, choose the tab "Activity", then "Waiting".
2. Under "For device", choose the device you want to know about.

At the top you see how many files are missing and how large they are together. If the device is off, the list waits with it: the files travel as soon as both are on.

## Statistics and pool events

- **"Statistics"** shows how many files changed on each of the last 7 days, here and on other devices.
- **"Pool events"** shows who created the pool, joined, left or was removed, and when settings were changed. That helps if a device has disappeared from the pool.

## On the command line

```bash
blackup pool history Documents --path Invoices/     # who changed what
blackup pool history Documents --device desktop --since 7d
blackup pool pending Documents                      # what this device is missing
blackup pool pending Documents --device desktop     # what the other one is missing
blackup pool stats Documents
blackup pool events Documents
```

`history` and `events` show the newest 50 entries, `pending` shows 100 files. `--limit 200` shows more. For everything use `--limit 0` with `history` and `events`, and `--all` with `pending`.

## What can go wrong

- **"No changes recorded."** The path in the filter must begin at the pool folder, so `Invoices/`, not `/home/you/Documents/Invoices/`.
- **The number under "Waiting" does not go down.** One of the two devices is off, paused, or cannot be reached: [Devices do not find each other](devices-do-not-connect.md).
- **A line says "gap".** This device could not record for a while. Changes from that time are missing in the list. The files themselves are not affected.
- **A missing file is not in the list.** It may be on the list of [files that are not synced](ignored-files.md).
