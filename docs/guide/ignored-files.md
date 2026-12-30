# Files that are not synced

*Deutsch: [ignored-files.de.md](ignored-files.de.md)*

You need this when some files in a pool should not go to the other devices, or when a file does not arrive and you wonder why.

Each pool has an ignore list. What matches it stays where it is: it is neither sent nor received. The list applies to **all devices** of the pool. If you change it on one, the others take it over.

> **Careful: if you delete, rename or move a folder on one device, the ignored files inside it are deleted on the other devices. No version of them is kept.** They cannot be brought back. [What this means for you](#when-you-delete-a-folder-with-ignored-files-in-it)

[Film: Leave files out of a pool](https://blackup.app/films/en/ignore.mp4)

In the film the tab "Settings" of the pool is opened. The line `*.tmp` is added under "Ignored files". After "Save ignore list" the window says "Ignore list saved."

## The list every new pool starts with

**Look at it before you share photos or papers.** A folder with one of these names is left out without a message, wherever it lies in the pool:

| Names | What they usually are |
|---|---|
| `build`, `dist`, `target`, `.next` | results that a program for developers can make again |
| `node_modules`, `.venv`, `venv`, `.gradle` | downloaded parts of software projects |
| `.cache`, `__pycache__`, `.pytest_cache`, `.mypy_cache`, `.ruff_cache` | temporary stores |
| `.DS_Store`, `Thumbs.db`, `*.swp` | small helper files of macOS, Windows and an editor |

Do you have a folder of your own named `build`, for example with photos of building a house? Then delete the line `(?d)build` from the list, or rename the folder.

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

- On the desktop `House` is deleted, **together with `build` and everything in it**.
- The synced files from `House` are kept on the desktop as earlier versions. **The files from `build` are not.** They are gone for good.
- You get no warning, neither on the laptop nor on the desktop.

The same happens if you **rename or move** `House` on the laptop. For the desktop that means: delete the old folder, create a new one. The synced files move along, `build` is gone.

So keep nothing important in an ignored file or folder that lies inside a synced folder. Either let it be synced, or put it in a place outside the pool.

The `(?d)` in front of a line causes this. It allows blackup to delete ignored files that are in the way when a folder is removed. The lines a new pool starts with have it, and `blackup pool ignores … add` puts it in front of yours. Lines you type in the window or with `edit` are saved exactly as you write them.

**Without `(?d)` the ignored files stay.** To protect your `build` folders, change the line `(?d)build` to `build`. The price: after `House` was deleted on the laptop, the folder with `build` in it stays on the desktop, and the desktop is shown as not up to date until you move `build` away or delete it there yourself.

## On the command line

```bash
blackup pool ignores Projects                        # show the list
blackup pool ignores Projects add '*.tmp' /export
blackup pool ignores Projects remove build
blackup pool ignores Projects edit                   # change the whole list in an editor
```

Put patterns with `*` or `!` in single quotes. Otherwise the terminal changes them. `add` puts new lines at the end. For an exception with `!`, which must stand further up, use `edit`. `edit` opens the program that is set in the variable `VISUAL` or `EDITOR`, otherwise `vi`, which is hard to use for beginners. This opens the simple editor nano: `EDITOR=nano blackup pool ignores Projects edit`. Lines that begin with `#` are dropped there.

## What can go wrong

- **A file does not arrive.** Look whether its name or the name of a folder above it is on the list.
- **You add a pattern, but the file is still on the other device.** A pattern deletes nothing. The file stays wherever it already is, and from now on each device has its own. Delete it by hand where you do not want it.
- **"This list was changed elsewhere while you were typing."** Another device changed the list. Click "Use this list" to take that one over, or save again to replace it with yours.
- **An exception has no effect.** The `!` line stands too far down.
