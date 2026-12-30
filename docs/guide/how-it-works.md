# How it works in five words

*Deutsch: [how-it-works.de.md](how-it-works.de.md)*

Read this first: with five words you understand every other page, and every label in the window.

blackup keeps folders the same on your own Linux devices. You change a file on the laptop, and a moment later the desktop has the change too. The files travel directly between your devices. No cloud service stores them.

## The five words

**Pool.** A folder that several devices keep in sync. The pool has a name, for example Documents. On each device it is an ordinary folder, and it may lie in a different place on each: `/home/you/Documents` on one, `/home/you/work/docs` on the other. A device can be in many pools.

**Device.** A computer on which blackup runs. All devices in a pool have the same rights: each can change files, invite another device or remove one. There is no main device.

**Invite code.** The key to a pool, a long text that starts with `BLK1-`. You get it when you create a pool and enter it on the next device. Whoever has the code can join while the pool is open for new devices, so send it privately.

**Hub.** A device that is always on, usually a small rented server. You do not need one. It helps in two ways: devices that are never on at the same time exchange their changes through it, and it can make encrypted backups. The hub holds the files of its pools unencrypted, so it must be a computer you trust. More: [Do I need a hub?](need-a-hub.md)

**Version.** An earlier content of a file. When a change arrives from another device, blackup puts the replaced or deleted file aside for 7 days. A hub with backups keeps versions for much longer. From these versions you [get files back](deleted-file.md).

## An example

You have a laptop and a desktop.

1. On the laptop you create the pool Documents from your folder. You get an invite code.
2. On the desktop you join with this code and choose a folder there.
3. Both folders now have the same files. If you change something on one device, the other one follows.
4. Is the desktop off? Then the laptop waits. The changes travel when both are on at the same time.

## What blackup is not

- **Not a backup by itself.** If you delete a file, it is deleted on all devices. Read [What happens to your files](your-files.md) before you use blackup for files that matter.
- **Not a cloud storage.** There is no website where you see your files, and no link you can send to other people.
- **Not for Windows, macOS or phones.** blackup runs on Linux.

## What does the work inside

The transfer is done by [Syncthing](https://syncthing.net), a free program for syncing folders. blackup starts its own Syncthing and looks after it. If you already use Syncthing yourself, blackup leaves yours alone.

Connections between your devices are encrypted. To find each other over the internet, they use the public servers of the Syncthing project. These see the address of your device, but not your files. If no direct connection is possible, the encrypted data goes through a relay server of the same project.

Next: [Install](install.md)
