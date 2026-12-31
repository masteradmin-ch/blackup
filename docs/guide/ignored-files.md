# Files that are not synced

*Deutsch: [ignored-files.de.md](ignored-files.de.md)*

You need this when some files in a pool should not go to the other devices, or when a file does not arrive and you wonder why.

Each pool has an ignore list. What matches it stays where it is: it is neither sent nor received. The list applies to **all devices** of the pool. If you change it on one, the others take it over.

> **Careful: ignored files exist only on their own device.** If you delete, rename or move a folder on one device, the other devices keep the ignored files inside it for a while, normally 7 days, and then delete them. [What this means for you](#when-you-delete-a-folder-with-ignored-files-in-it)

[Film: Leave files out of a pool](https://blackup.app/films/en/ignore.mp4)

In the film the tab "Settings" of the pool is opened. The line `*.tmp` is added under "Ignored files". After "Save ignore list" the window says "Ignore list saved."

## The list every new pool starts with

A file or folder with one of these names is left out without a message, wherever it lies in the pool:

| Names | What they usually are |
|---|---|
| `node_modules`, `.venv`, `venv`, `.gradle` | downloaded parts of software projects |
| `.next`, `.cache`, `__pycache__`, `.pytest_cache`, `.mypy_cache`, `.ruff_cache` | results and temporary stores that a program makes again |
| `.DS_Store`, `Thumbs.db`, `*.swp` | small helper files of macOS, Windows and an editor |

Does the folder contain software projects? Then tick "This folder contains software projects" when you create the pool, or add `--software` on the command line. The list then also has `build`, `dist` and `target`: results that a program for developers can make again.

**A pool that was created with version 0.8.0 or older keeps its list, and `build`, `dist` and `target` are on it unless somebody deleted them.** Do you have a folder of your own with such a name in it, for example `build` with photos of building a house? Then delete the line `build` from the list, or rename the folder.

## In the window

1. Open the pool and choose the tab "Settings".
2. Under "Ignored files" there is one pattern per line. Add a line or delete one.
3. Click "Save ignore list".

If you delete a line, the files that were left out until now are synced from then on.

## What you can write

| Line | Leaves out |
|---|---|
| `export` | every file and every folder with this name, wherever it lies |
| `*.tmp` | everything that ends in `.tmp` |
| `/export` | only `export` directly in the pool folder |
| `/Videos/raw` | only this one folder |
| `!important.tmp` | nothing: this file is synced in spite of a later line such as `*.tmp` |
| `// text` | nothing: a note for yourself |

The first line that matches decides. So an exception with `!` must stand **above** the line it is an exception to.

## When you delete a folder with ignored files in it

An example: the folder `House` is synced. On the desktop it also contains the ignored folder `build` with your own files. They exist only there. Now you delete `House` on the laptop.

- On the desktop `House` disappears as well, after about a minute. It can take up to about an hour if some files of this pool could not be synced for a while already.
- The synced files from `House` are kept on the desktop as [earlier versions](where-versions-come-from.md).
- The files from `build` are **moved aside on the desktop**. A hint under "Messages" on the desktop says where they are and until when.

The same happens if you **rename or move** `House` on the laptop. For the desktop that means: delete the old folder, create a new one. The synced files move along, `build` is moved aside.

If a device is paused, it does all this after you resume.

### Where the files are, and for how long

They stay on the same device, in the hidden folder `.stversions` of the pool. An example:

```
/home/you/Documents/.stversions/.blackup-ignored/20261231-115229/House/build
```

The number is the date and the time in UTC, so it can differ from your clock by some hours. After it comes the old path. If this happens again later, there are several such folders side by side. The hint names only the newest. If the same folder is concerned again within 24 hours, the hint changes, but you get no new message.

They stay for as many days as the pool's tab "Settings" on this device says at "Keep local versions for (days)": 7 unless you changed it, and also 7 if it says 0. Then blackup deletes them for good. They are not under "Earlier versions", they are not synced, and they are in no backup. If this device [leaves the pool](pool-devices.md#leave-a-pool), the files stay where they are for good and the hint goes: then get them back or delete them yourself.

### Get the files back

1. On the device that shows the hint, click "Open folder". On the command line, `blackup notify status` shows the path. If the path is very long or has unusual characters, it is not exact there: `blackup notify status --json` shows it unchanged, after `"folder"`. If you look for the folder yourself: it is hidden, and in many file managers Ctrl+H shows it.
2. Copy what you need to the place where you want it, for example into the renamed folder.

**Does the hint say that they are kept on the hub?** Then the files are on the hub, not on your device, and "Open folder" is not offered. Copy them over before the date in the hint, for example with `scp -r blackup@hub.example.org:'<path from the hint>' ~/rescued`. Ask whoever looks after the hub if you cannot log in there.

Does a name end in `.kept`? blackup adds this to names that look like an earlier version, such as `a~20261231-115229.txt`. Otherwise Syncthing would delete the file there. Remove every `.kept` at the end when you copy the file back.

### What is still deleted for good

- **What is in `node_modules` and under the other names in the table above.** blackup put these lines on the list, and it takes their contents for throwaway files. A line with one of these names that you typed in yourself may be treated the same way. So if you keep something of your own under such a name, delete the line, save the list, type the line again and save once more. Do both right after each other: in between these files are synced, and what reaches the other devices stays there.
- **Ignored files on a device with version 0.8.0 or older.** Each device protects only its own files. [Update](updates.md) all of them.
- **Ignored files on the device where you delete the folder yourself.** There blackup keeps nothing. At most they are in the trash of your file manager.

So keep nothing important in an ignored file or folder that lies inside a synced folder. Either let it be synced, or put it in a place outside the pool.

You may remember `(?d)` in front of the lines from older versions. blackup no longer shows it, and you do not need to type it.

## On the command line

```bash
blackup pool ignores Projects                        # show the list
blackup pool ignores Projects add '*.tmp' /export
blackup pool ignores Projects remove '*.tmp'
blackup pool ignores Projects edit                   # change the whole list in an editor
```

Put patterns with `*` or `!` in single quotes. Otherwise the terminal changes them. `add` puts new lines at the end. For an exception with `!`, which must stand further up, use `edit`. `edit` opens the program that is set in the variable `VISUAL` or `EDITOR`, otherwise `vi`, which is hard to use for beginners. This opens the simple editor nano: `EDITOR=nano blackup pool ignores Projects edit`. The two lines at the top that begin with `#` come from blackup and are not saved. Begin your own notes with `//`.

## What can go wrong

- **A file does not arrive.** Look whether its name or the name of a folder above it is on the list.
- **You add a pattern, but the file is still on the other device.** A pattern deletes nothing. The file stays wherever it already is, and from now on each device has its own. Delete it by hand where you do not want it.
- **"This list was changed elsewhere while you were typing."** Another device changed the list. Click "Use this list" to take that one over, or save again to replace it with yours.
- **A folder was deleted on one device but stays on another.** blackup could not move the ignored files in it aside. See [A deleted folder stays](states-and-messages.md#a-deleted-folder-stays).
- **An exception has no effect.** The `!` line stands too far down.
