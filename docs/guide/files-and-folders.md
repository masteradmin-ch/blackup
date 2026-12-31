# Files and folders

*Deutsch: [files-and-folders.de.md](files-and-folders.de.md)*

You need this when you want to know where blackup keeps what, for example to copy its settings or to remove it.

## In a pool folder

Besides your own files you find these, which begin with a dot and are therefore hidden. They are not synced.

| Name | What it is |
|---|---|
| `.stversions` | replaced and deleted files, see [What happens to your files](your-files.md). In `.blackup-ignored` in it are [ignored files that were moved aside](ignored-files.md#where-the-files-are-and-for-how-long) |
| `.stignore` | the [ignore list](ignored-files.md); blackup writes it, so change it in the window or with `blackup pool ignores` |
| `.stfolder` | a marker of Syncthing. Do not delete it: without it, syncing of this folder stops |

After you have left a pool you can delete all three. With `.stversions`, the kept files are gone too.

## The files of blackup itself

`~` is your home folder. "State" is what blackup remembers about its work.

| What | Default location | With `BLACKUP_HOME` set |
|---|---|---|
| settings (`config.json`) | `~/.config/blackup/` | `$BLACKUP_HOME/` |
| state: `state.json`, Syncthing home `syncthing/`, pool control data `pools/`, history, `aside.json`, `backup/`, `notify/`, `remote/`, `catalogue/` (0700) | `~/.local/state/blackup/` | `$BLACKUP_HOME/` |
| daemon socket `blackup.sock` | `$XDG_RUNTIME_DIR/` (usually `/run/user/<uid>`) if it is the user's private folder; else `/run/user/<uid>/` if it is the user's private folder, else the state folder | `$BLACKUP_HOME/` |
| GUI settings `gui.json` / `gui-state.json` | `~/.config/blackup/` / `~/.local/state/blackup/` | `$BLACKUP_HOME/gui/` |
| key for restores via the hub | `~/.ssh/blackup_restore` | `$BLACKUP_HOME/remote/id_ed25519` |
| restored files (`restore_dir`) | `~/blackup-restore/` | same, unless set in `config.json` |

`BLACKUP_HOME` is meant for tests and for several independent instances on the same machine. The command line, the window and the program in the background must all see the same value ([why](configuration.md#environment-variables)).

Which files the installation creates: [Other ways to install](other-ways-to-install.md#options-of-the-install-script). How to remove everything: [Go back or uninstall](go-back-or-uninstall.md#uninstall).
