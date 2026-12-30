# Without the hub

*Deutsch: [without-the-hub.de.md](without-the-hub.de.md)*

You need this when you have no hub, or when it cannot be reached right now, for example while travelling.

## What still works

| | No hub at all | Hub exists, but cannot be reached |
|---|---|---|
| Sync between your devices | yes, while they are online | yes, while they are online |
| See and bring back what this device kept | yes | yes |
| See earlier days | no | yes, from the list this device fetched last |
| Search for deleted files | only those this device kept | yes, in the same list |
| Bring back a state from the hub or the backup | no | not until the hub answers again |

A device that makes backups itself is an exception: its own backups work without a hub.

## In the window, when the hub cannot be reached

1. Open the pool and choose the tab "Earlier versions".
2. The notice "The hub cannot be reached" says from when the list is. Browse, search and choose earlier days as usual.
3. Versions marked "on this device" can be brought back now.
4. For all others the window says "Not possible right now: the hub cannot be reached." Do it later, when the hub answers.

This list exists only if this device has opened "Earlier versions" of this pool before, while the hub was reachable. So open it once before you travel.

The hub goes on making backups by itself. That your device cannot reach it does not mean that a backup failed.

## On the command line

```bash
blackup pool browse Documents --search norway          # uses the last list and says how old it is
blackup pool versions Documents budget-2026.ods        # shows what this device kept
blackup pool restore Documents budget-2026.ods --version "local:budget-2026~20261220-104100.ods" --beside
```

`pool restore` with `--at` stops while the hub is missing, because it could otherwise take an older version than you expect without telling you. Name a version that begins with `local:` instead.

## What can go wrong

- **"No hub is set up"** This device does not know the hub, even though you may have one. [Connect it](connect-to-hub.md).
- **"The hub cannot be reached" stays, although the hub is running.** Syncing with the hub and asking it for versions are two different connections. The second one uses SSH and has to be set up for each device. See [Earlier versions are missing](versions-missing.md).
- **No earlier day can be chosen.** This device never fetched the list. Wait until the hub can be reached and open the tab again.
