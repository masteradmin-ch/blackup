# Install

*Deutsch: [install.de.md](install.de.md)*

Do this once on every device that should share folders. It takes a few minutes.

There is no film here, because everything happens in a terminal: a window in which you type commands. On most desktops you find it in the menu as "Terminal" or "Konsole". Copy the commands from this page line by line.

## What you need

- **Linux on a normal 64-bit PC.** `uname -m` must print `x86_64`. There is no ready-made version for ARM, such as the Raspberry Pi.
- **For the window: Ubuntu 24.04, Debian 13, Fedora 40 or newer.** On an older system install only the command line, see below.
- **Syncthing 2.** It transfers the files. Debian 13 and Ubuntu 24.04 have version 1 in their own packages, which is too old.

You do not need an account, and blackup itself needs no administrator password. Only the installation of Syncthing does.

## 1. Install Syncthing 2

**Fedora:**

```bash
sudo dnf install syncthing
```

**Arch Linux:**

```bash
sudo pacman -S syncthing
```

**Debian and Ubuntu:** add the package source of the Syncthing project first, then install from it. These are the commands from [apt.syncthing.net](https://apt.syncthing.net):

```bash
sudo apt-get update
sudo apt-get install curl
sudo mkdir -p /etc/apt/keyrings
sudo curl -L -o /etc/apt/keyrings/syncthing-archive-keyring.gpg https://syncthing.net/release-key.gpg
echo "deb [signed-by=/etc/apt/keyrings/syncthing-archive-keyring.gpg] https://apt.syncthing.net/ syncthing stable-v2" | sudo tee /etc/apt/sources.list.d/syncthing.list
sudo apt-get update
sudo apt-get install syncthing
```

**Another distribution:** if its package is too old, download the program from [syncthing.net](https://syncthing.net/downloads/), unpack it and copy the file `syncthing` to `/usr/local/bin`.

Now check the version:

```bash
syncthing --version
```

The line must begin with `syncthing v2`. You do not have to start or set up Syncthing. blackup does that.

## 2. Install blackup

```bash
curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh
bash install.sh
```

The first line downloads the install script. You can open and read it before you run it. The second line downloads the latest release, checks that the files are complete and undamaged, and installs them for your user only.

At the end you see lines like these:

```
installed /home/you/.local/bin/blackup
installed /home/you/.local/bin/blackup-gui (menu entry: blackup; it adds its own autostart entry on first start)
daemon restarted (systemd user unit blackup)
```

If something is missing, the last lines say what: `Missing: Syncthing 2 …` means step 1, and `The window needs glibc 2.39 …` means that this system is too old for the window. blackup is installed in both cases.

The "daemon" is the part of blackup that works in the background. From now on it starts when you log in, and it runs while you are logged in.

**Without the window**, for example on a server or an older system:

```bash
bash install.sh --no-gui
```

## 3. Check that it runs

```bash
blackup status
```

It looks like this:

```
Device:    laptop (2BGCBH4-…)
Version:   blackup v0.8.1
Syncthing: v2.2.0 running (pid 2750), 0 restart(s)

No pools yet. Create one with: blackup pool create <name> --path <dir>
```

## 4. Open the window

Open the menu of your desktop and start "blackup". The overview says "No pools yet." and offers "Create pool" and "Join pool". A small icon also appears in the bar of your desktop, see [The tray icon](tray-icon.md).

From this first start on, the icon also comes back by itself when you log in.

Next: [Your first pool](first-pool.md)

## What can go wrong

- **`blackup: command not found`.** Your terminal does not look into the folder `~/.local/bin` yet. Log out and in again. If that does not help, run `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile` and log in once more.
- **`blackup daemon is not running`.** Most often Syncthing is missing or too old. The install script says so in its last lines. Run `syncthing --version`, then repeat step 1. blackup tries again every few seconds, so it then starts by itself. The reason is in `journalctl --user -u blackup -n 20`. More: [blackup does not start](does-not-start.md).
- **`curl: command not found`.** Install it: `sudo apt-get install curl` or `sudo dnf install curl`.
- **The window does not open.** Start it from the terminal to see the message: `~/.local/bin/blackup-gui`. `GLIBC_2.39 not found` means that your system is too old for the window (the install script says so too). The command line works anyway. More: [Tray icon and window](tray-and-window.md).
- **You see no icon on GNOME.** GNOME shows such icons only with an extension, see [The tray icon](tray-icon.md).
- **`no systemd user session`.** Your system starts programs in another way, for example in a container. Then start blackup with "Start blackup" in the window, or as described in [Without systemd](other-ways-to-install.md#without-systemd).
- **You already run Syncthing yourself.** Both want port 22000 (a port is a numbered entrance for network connections). They can run side by side, but give blackup another one: [Devices do not find each other](devices-do-not-connect.md).

## Other ways

- **From the source code** (command line only, needs Go 1.26 or newer): `git clone https://github.com/masteradmin-ch/blackup.git`, then follow [From the source code](other-ways-to-install.md#from-the-source-code).
- **Without internet, by hand, or a certain version:** [Other ways to install](other-ways-to-install.md).
- **On a device that should work without anybody logged in:** [Run without anybody logged in](other-ways-to-install.md#run-without-anybody-logged-in).
- **On a hub:** not with this script, see [Set up a hub](set-up-a-hub.md).
- **Remove blackup again:** [Go back or uninstall](go-back-or-uninstall.md). Your files stay.
