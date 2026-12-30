# One file, two versions

*Deutsch: [conflicts.de.md](conflicts.de.md)*

You need this when blackup says "offer.md has two versions". That is called a conflict: two devices changed the same file before they could exchange it, for example because one of them was offline.

Nothing is lost. Both versions are there, and you choose which one to use.

[Film: Solve a conflict](https://blackup.app/films/en/conflict-solve.mp4)

In the film the file `offer.md` has two versions. "Show differences" shows the lines that are not the same. Then the other version is chosen and confirmed with "Yes, do it". At the end the window says "Done for 1 file." and offers a link to the version that was put away.

## In the window

1. In the overview, click "Choose" next to the file. Or open the pool and choose the tab "Conflicts".
2. You see both versions with date and size: "In use now" is the one that has the name of the file. "Other version" is the one lying next to it.
3. Click "Show differences". Lines with - are only in the version in use, lines with + only in the other one. This works for text files, not for pictures or office documents. For those, open both files in the pool folder and compare them.
4. Choose:
   - "Keep the one in use": the file stays as it is.
   - "Use the version of …": the other version takes its place.
5. The window says what will happen. Click "Yes, do it".

The choice applies to all devices. The version you did not choose is put away and can be brought back for 7 days, unless you changed that number. You find it on this device under "Earlier versions".

Do you need something from both versions? Open both files, copy the missing part into the file in use, save it, and then choose "Keep the one in use".

## Many files at once

[Film: Solve many conflicts at once](https://blackup.app/films/en/conflict-many.mp4)

In the film six files have two versions, four of them in the folder `Invoices`. The folder filter shows only these four. "Keep the one in use for all" settles them together, and two files are left.

1. Type the beginning of the path into "Folder filter", for example `Invoices/`.
2. Click "Keep the one in use for all". Only the files you see are affected.
3. Click "Yes, do it".

Or tick single files, or "Select all shown". Then you can also click "Use the other version for the selected".

## Changed here, deleted there

[Film: Changed here, deleted there](https://blackup.app/films/en/conflict-deleted.mp4)

In the film the file was deleted on one device and changed on another. The entry says "Deleted here". After "Bring back the version of …" and the confirmation the file is there again.

Choose "Leave it deleted" if you no longer need the file.

## On the command line

```bash
blackup pool conflicts Documents                              # list them
blackup pool conflicts Documents resolve                      # decide one after the other
blackup pool conflicts Documents resolve --all --keep current # keep the one in use everywhere
```

The second command asks for each file. Type a letter and press Enter: `k` keeps the version in use, `o` takes the other one, `d` shows the differences, `s` skips the file, `q` stops. To decide only about one folder, use `--under Invoices/` in place of `--all`. `--keep copy` takes the other version. All details: [Conflicts](../operation.md#56-conflicts).

## How the files lie in the folder

The version in use has the normal name, for example `offer.md`. The other one lies next to it with a long name, for example `offer.sync-conflict-20261230-205751-LRVCJKQ.md`. blackup takes the version that was changed last as the one in use. That need not be the better one.

The last part of the long name is **not** the device the other version comes from. Go by date and content.

## What can go wrong

- **You chose the wrong version.** Click "Look at the earlier version" in the line that appears after your choice, or open the tab "Earlier versions" and bring it back: [Get an older version of a file](older-version.md).
- **"Not done: changed since it was listed".** Somebody has just saved the file. Look at it again and choose again.
- **The same file has a conflict again and again.** It is open on two devices, or a program keeps writing to it. Close it on one device. If it belongs to a program, [do not sync it](ignored-files.md).
- **Files below `.git` appear.** These are internal files of Git, a tool for programmers. Click "Set it on this device" if the window offers it, and do that on every device. On the command line: `blackup device git-settings --apply`. For `.git/index`, keep the one in use. Be careful with other files below `.git`: a wrong choice can hide commits.
- **"Syncing is paused".** Click "Resume" first. Choosing needs the connection to the other devices.
