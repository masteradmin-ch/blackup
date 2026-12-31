# Other ways to install

*Deutsch: [other-ways-to-install.de.md](other-ways-to-install.de.md)*

You need this when the normal way on the page [Install](install.md) does not suit: a certain version, no internet, no systemd, or your own build. Syncthing 2 is needed in every case.

## Options of the install script

```bash
bash install.sh [--version vX.Y.Z] [--no-gui] [--no-service] [--from DIR] [--prefix DIR]
```

| Option | Effect |
|---|---|
| (none) | the latest version, with the window |
| `--version v0.8.1` | exactly this version |
| `--no-gui` | without the window |
| `--no-service` | does not set up the start at login and does not restart blackup |
| `--from DIR` | takes the files from the folder `DIR` instead of the internet |
| `--prefix DIR` | installs below `DIR` instead of `~/.local`, for a trial. Your real blackup is left alone |

The script checks every file against the checksums of the release. If one does not match, it installs nothing. This protects against broken downloads. It does not protect against a forged release, because the checksums come from the same place.

It creates these files:

| File | What it is |
|---|---|
| `~/.local/bin/blackup` | the program for the background and the command line |
| `~/.local/bin/blackup-gui` | the window |
| `~/.local/share/applications/blackup-gui.desktop` | the entry in the menu of your desktop |
| `~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png` | its icon |
| `~/.config/systemd/user/blackup.service` | starts blackup when you log in |

At its first start the window adds `~/.config/autostart/blackup-gui.desktop`, so that the tray icon appears at login.

## Without internet

1. On a computer with internet, open the [releases on GitHub](https://github.com/masteradmin-ch/blackup/releases/latest) and download all files listed there into one folder. The file `install.sh` is not among them. Get it as described under [Install](install.md#2-install-blackup) and put it into the same folder.
2. Copy the folder to the other computer, for example with a USB stick.
3. There, run this in the folder:

   ```bash
   bash install.sh --from .
   ```

## By hand, without the script

This installs only the command line. Download the files of the release into an empty folder, open a terminal there, and run:

```bash
sha256sum -c SHA256SUMS                # every line must end in OK
install -Dm755 blackup-linux-amd64 ~/.local/bin/blackup
mkdir -p ~/.config/systemd/user
sed "s|@BINDIR@|$HOME/.local/bin|" blackup.service.in > ~/.config/systemd/user/blackup.service
systemctl --user daemon-reload
systemctl --user enable --now blackup
blackup status
```

## From the source code

This installs only the command line, too. You need `git`, `make` and Go 1.26 or newer.

```bash
git clone https://github.com/masteradmin-ch/blackup.git
cd blackup
make install
systemctl --user enable --now blackup
```

To update, run `git pull`, `make install` and `systemctl --user restart blackup`. `blackup update` does not work with your own build. How to build the window: [Development](../development.md).

## Run without anybody logged in

Normally blackup stops when you log out. On a computer that is always on, allow it to go on:

```bash
sudo loginctl enable-linger $USER
```

From then on it also starts with the computer. `sudo loginctl disable-linger $USER` undoes this.

## Without systemd

systemd is the part of most Linux systems that starts programs in the background. Where it is missing, for example in many containers, start blackup yourself:

```bash
mkdir -p ~/.local/state/blackup
nohup setsid ~/.local/bin/blackup daemon >>~/.local/state/blackup/daemon.log 2>&1 &
```

Or click "Start blackup" in the window. A second start does no harm: it ends by itself. Messages are in the file `~/.local/state/blackup/daemon.log`.

To stop it:

```bash
pkill -u "$(id -u)" -f "^$HOME/.local/bin/blackup daemon"
```

To start it at every login, put the start command into a file that runs then, for example `~/.profile`. A ready-made script: [Running without systemd](../operation.md#4-running-without-systemd).

## Complete commands with the Tab key

For the shell bash, with the package `bash-completion` installed:

```bash
mkdir -p ~/.local/share/bash-completion/completions
blackup completion bash > ~/.local/share/bash-completion/completions/blackup
```

Open a new terminal. `blackup completion zsh --help` and `blackup completion fish --help` explain it for the other shells.

## What can go wrong

- **"missing in … : …".** With `--from`, a file is missing in the folder. All files of the release and `SHA256SUMS` must be there.
- **"checksum mismatch: nothing was installed".** A file is damaged. Download it again.
- **"refusing path with whitespace …".** The script does not accept folders with spaces or special characters. Choose another one with `--prefix`.
- **"unit blackup is disabled: left that way".** You switched the start at login off earlier. The script respects that. To switch it on again: `systemctl --user enable blackup`.
- **The window starts slowly in a container.** Without FUSE, a part of Linux, it has to unpack itself at every start. That takes a few seconds.
