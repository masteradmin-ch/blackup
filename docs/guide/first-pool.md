# Your first pool

*Deutsch: [first-pool.de.md](first-pool.de.md)*

You need this when blackup is [installed](install.md) and you want to share the first folder. A pool is a folder that your devices keep in sync.

[Film: Create the first pool](https://blackup.app/films/en/first-pool.mp4)

In the film the overview says "No pools yet." After a click on "Create pool" two fields are filled in: the name Documents and the folder. "This folder contains software projects" is left unticked, because there are none in it. A second click on "Create pool", and the invite code for the other devices appears.

## In the window

1. Open blackup. In the overview, click "Create pool". If you already have a pool, click "Add pool" on the left and then "Create a new pool".
2. Type a "Name", for example Documents. All devices will see it.
3. Type the path of the "Folder", for example `/home/you/Documents`, or click "Choose…" and pick it. The folder may already contain files. If it does not exist, blackup creates it.
4. Tick "This folder contains software projects" only if that is so. Then folders named `build`, `dist` and `target` are not synced.
5. Click "Create pool".
6. The page "Invite to Documents" shows the invite code. Click "Copy code".

[Film: Copy the invite code](https://blackup.app/films/en/copy-code.mp4)

The film shows the last step: one click on "Copy code", and the window says "Copied. The clipboard is cleared in 60 seconds."

Now bring the code to your second device: [Add a second device](second-device.md).

You can always find the code again: open the pool on the left and click "Invite a device".

**Treat the code like a key.** Whoever has it can join and gets all files of the pool, as long as the pool is open. Send it to yourself in a private way, for example with an encrypted messenger or your password manager.

## On the command line

```bash
blackup pool create Documents --path ~/Documents
blackup pool invite Documents                      # shows the code again
```

The first command creates the pool and prints the invite code. For a folder with software projects, add `--software`: then folders named `build`, `dist` and `target` are not synced.

## Which folder is a good choice?

Take a folder with files you work on yourself: documents, photos, projects. Start with something small, and read [What happens to your files](your-files.md) before you add what matters.

These do not belong in a pool:

- **Your whole home folder.** blackup refuses it, and also system folders such as `/etc`. Programs constantly write their own data there.
- **Databases and virtual machines while they run.** Their files change all the time and fit together only as a set. The copy on the other device would be unusable.
- **Folders in which a program keeps its own data**, such as the profile of a browser. If the program runs on two devices, both change the same files.
- **A folder that another service already syncs**, such as Nextcloud, Dropbox or your own Syncthing. The two would work against each other.

Some names are left out from the start, for example `node_modules` and `.cache`. Programs can make again what is in them at any time. The whole list, and how to change it: [Files that are not synced](ignored-files.md).

## What can go wrong

- **"path is not allowed as a pool folder".** You chose your home folder, a system folder or a folder that belongs to blackup itself. Take a folder inside your home folder.
- **"path is inside pool …"** or **"contains pool".** A pool cannot lie in another pool. Take a folder outside of it.
- **"a pool named … already exists on this device".** Choose another name.
- **"it looks like a pool ID".** A name must not have exactly 16 characters that are all small letters and digits from 2 to 7. Add a capital letter or a space.
- **"path is not writable".** The folder belongs to another user, for example to the administrator.
- **"Syncing is paused".** Click "Resume" first, see [Pause](pause.md).
