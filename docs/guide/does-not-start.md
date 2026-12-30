# blackup does not start

*Deutsch: [does-not-start.de.md](does-not-start.de.md)*

You need this when the window says "blackup is not running", the terminal says `blackup daemon is not running`, or syncing does not come back after a pause.

blackup has two parts: a program in the background that syncs (the daemon), and the window that shows it. This page is about the first one.

[Film: Start blackup from the window](https://blackup.app/films/en/start-blackup.mp4)

In the film the window shows "blackup is not running". One click on "Start blackup", a short wait, and the overview says "Everything is fine".

## In the window

1. Click "Start blackup". It can take a moment.
2. If it does not work, read the line "Reason".
3. If the window cannot find the program, enter its place under "Program" and click "Save path". Usually it is `/home/you/.local/bin/blackup`.

## On the command line

1. Try to start it, then look:

   ```bash
   systemctl --user start blackup
   blackup status
   ```

2. Still nothing? The end of the log names the reason:

   ```bash
   systemctl --user status blackup
   journalctl --user -u blackup -n 50
   ```

   Without systemd: start it by hand with `blackup daemon` and read what it writes.

## What does it say?

| Message | What to do |
|---|---|
| `blackup daemon is still starting, try again in a moment` | Wait. It can take up to 90 seconds. |
| `cannot run syncthing: …` | Syncthing is missing. blackup uses this program to transfer files. Install version 2 or newer, see [Install](install.md). |
| `syncthing … is too old, need v2.x or newer` | The packages of Debian and Ubuntu are too old. Take Syncthing from its own site, see [Install](install.md). |
| `another blackup daemon is already running for this BLACKUP_HOME` | It is running already. If it runs twice, end the one you started by hand. |
| `config.json: json: unknown field "…"` | There is a typing mistake in the settings file, or it comes from a newer blackup. Correct the line, see [config.json and environment](configuration.md). |
| `default_pool_dir must be an absolute path` | Write the full path in `config.json`, beginning with `/` and without `~`. |
| `the running daemon is older; restart it` | `systemctl --user restart blackup` |

## After a pause

"Syncing did not start again after the pause" means that blackup runs, but Syncthing does not. blackup tries again every 30 seconds by itself. "Try again" does it at once. If it stays like this, the log says why; the first three lines of the table are the usual causes. Restarting the device is worth a try.

## What can go wrong

- **It runs, but not after the next login.** `systemctl --user enable blackup` makes it start with your login.
- **It stops when you log out.** That is normal. On a device that should go on without you, such as a server: `loginctl enable-linger`
- **The terminal says it is not running, but the window works.** Both must run as the same user. If you set `BLACKUP_HOME`, set it for both.
