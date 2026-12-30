# Do I need a hub?

*Deutsch: [need-a-hub.de.md](need-a-hub.de.md)*

You need this page when blackup already syncs your devices and you wonder whether one more, always-on device is worth it.

A hub is an ordinary device in your pools that is always switched on: a small rented server or a computer at home. blackup works without one.

## What a hub changes

| | Without a hub | With a hub |
|---|---|---|
| Two devices sync | only while both are on | also one after the other; the hub passes changes on |
| Going back to an earlier day | no | yes, if the hub makes backups |
| All your devices are lost | files are gone | files are on the hub and in the backup |
| What you have to look after | nothing | a server: updates, disk space, an account for the backup |

You probably need one if your devices are rarely on at the same time, or if the files are important and have no other backup.

You probably do not need one if your devices often run together and you already back up the files in another way.

## Know this before you decide

- **The hub can read everything.** Your files lie on it unencrypted, as on your other devices. Whoever controls the hub, the provider of a rented server included, can read them and can admit or remove devices. Only use a machine you trust. Not every pool has to be on the hub: you decide for each one.
- **Syncing is not a backup.** A file you delete is deleted on the hub too. Only the backup, a separate copy in another place, protects against mistakes and lost machines.
- **The backup itself is encrypted.** Whoever holds the storage space cannot read it. But the hub knows the key, so whoever controls the hub can also read and delete the backup.
- **Backups are only tested with a Hetzner Storage Box.** That is rented storage space on the internet. Other places may work, but nobody has tried them, and the set-up script supports only this one.

## What you need for a hub

- A computer with Linux (64-bit Intel or AMD) and systemd that is always on, with enough disk space for all pools on it.
- An account on it that may use `sudo` without a password. It is needed once.
- For backups: a Hetzner Storage Box.
- Some practice with a terminal. The hub is set up on the command line; the window cannot do it.

A computer at home works too. While you are away, your devices then reach it through relay servers, which is slower. To bring back versions from it on the road, you also need SSH access to your home.

## Next

[Set up a hub](set-up-a-hub.md), then [turn on backups](turn-on-backups.md). If you decide against it: [Without the hub](without-the-hub.md) says what you still have.
