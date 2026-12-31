# Commands

*Deutsch: [commands.de.md](commands.de.md)*

You need this page to look up a command. For the way to do something step by step, take the page of that task.

Everything here works in a terminal. `blackup <command> --help` shows all options of a command, and every command knows `--json` for output that programs can read. A word in `<…>` is to be replaced, what stands in `[…]` can be left out, and `|` means "or".

| Command | Effect |
|---|---|
| `blackup status` | service, Syncthing and all pools |
| `blackup pause [--for 1h\|--until 18:00]` / `resume` | stop syncing on this device for a while ([details](../operation.md#6-pausing)) |
| `blackup pool list` / `show <pool>` | overview / details including members |
| `blackup pool create <name> --path <folder> [--software]` | create a pool, print the code (`--software`: do not sync folders named `build`, `dist` and `target`) |
| `blackup pool join <code>\|- [--path <folder>] [--name <n>]` | join a pool (`-`: code from standard input; default folder `~/blackup/<pool>`; `--name`: other local name) |
| `blackup pool invite <pool>` | show the current code |
| `blackup pool open` / `close <pool>` | allow / block joining |
| `blackup pool leave <pool> [--yes]` | leave (files stay); asks first in a terminal, `--yes` skips the question |
| `blackup pool remove <pool> <device> [--yes]` | remove a device, the code is renewed; asks first in a terminal, `--yes` skips the question |
| `blackup pool conflicts <pool>` | files changed on two devices at once; `… resolve` goes through them |
| `blackup pool ignores <pool>` | the [ignore list](ignored-files.md): what is not synced |
| `blackup pool ignores <pool> add <pattern>…` / `remove <pattern>…` / `edit` | change it; `edit` opens the whole list in `$VISUAL` or `$EDITOR`, otherwise `vi` |
| `blackup pool set <pool> --keep-versions <duration>\|off` | how long this device keeps replaced and deleted files (default 7 days, e.g. `14d`, `36h`) |
| `blackup pool pending <pool> [--device <device>] [--limit <n>\|--all]` | files still missing on this device or on another one (100 unless you say otherwise) |
| `blackup pool history <pool> [--since …] [--device …] [--path …] [--limit <n>]` | who changed what (recorded by each device for itself, 30 days; shows 50 entries, `--limit 0` all) |
| `blackup stats` / `blackup pool stats <pool>` | transfer statistics per peer / changes and sync state per pool |
| `blackup pool events <pool> [--limit <n>]` | who joined, left or was removed, and changed settings (shows 50 entries, `--limit 0` all; never the invite code) |
| `blackup device name [<name>]` | show/set the device name |
| `blackup device addresses [set <addr>...\|clear]` | fixed addresses of this device (e.g. for a hub) |
| `blackup update [--yes]` | install the latest version and restart the daemon; goes back by itself if that fails |
| `blackup update --check \| --auto-check on\|off` | look for a new version, or switch the daily check |
| `blackup device git-settings [--apply]` | show or set the Git settings that synced repositories need |
| `blackup pool versions <pool> <path>` | earlier versions of a file / states of a folder (also deleted ones) |
| `blackup pool browse <pool> [folder] [--at <time>] [--search <text>]` | look through a pool, also as it was, with what was deleted |
| `blackup pool restore <pool> <path>... (--at <time>\|--version <id>) [--to <folder>\|--in-place\|--beside] [--dry-run]` | bring back an earlier state (default: new folder under `~/blackup-restore`; `--beside`: a copy next to the original; `--dry-run`: only show what would happen) |
| `blackup backup init\|enable\|disable\|set\|status\|run\|log\|env\|reindex …` | backup with borg on this device (normally only on the hub) |
| `blackup backup status\|set <pool> --via-hub …` | on a client: show or change the hub's backup settings of this device's pools, if the hub allows it |
| `blackup backup remote-settings allow\|deny\|status` | on the hub: let pool members change their pools' backup settings, within limits |
| `blackup backup remote set <hub>` / `show` / `clear` | ask a hub for versions, restores and alarms |
| `blackup notify set\|enable\|disable\|test\|status\|history\|ack\|stale …` | alarms and channels (ntfy, mail, Uptime Kuma) |
| `blackup completion bash\|zsh\|fish\|powershell` | print a shell completion script (setup: [Tab key](other-ways-to-install.md#complete-commands-with-the-tab-key)) |
| `blackup version` | version of the binary |
| `blackup daemon` | run the background service in the foreground (systemd normally does that) |

## How to name a pool

`<pool>` is the name, the ID or the start of the ID (at least 4 characters). If several fit, the exact ID wins, then the name.

For this reason, a new pool cannot have a name that looks like a pool ID: 16 characters, only a to z and 2 to 7. If the pool you join has such a name, choose another one with `--name`. A pool that already has one keeps it and works as before. Only if its name is the ID of another pool on this device does the name mean that other pool. Then use its own ID. You find it with `blackup pool list --json` or on the page of the pool in the window.

## What only one of the two can do

The window and the command line do the same in most cases. These are the main exceptions:

- **Only on the command line:** switch backups of a pool on or off, start a backup, see past runs (`backup enable`, `disable`, `run`, `log`), allow others to change backup settings (`backup remote-settings`), set a hint for a device not seen for long (`notify stale`).
- **Only in the window:** language, colours, the icons of the devices, the start of the tray icon, notifications on the desktop.

Backups, messages and versions with all options: [Backup and restore](../backup.md).
