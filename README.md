# blackup

*Deutsch: [README.de.md](README.de.md)*

blackup keeps arbitrary folders in sync between your Linux machines, with no
cloud and no central server. Under the hood it uses
[Syncthing](https://syncthing.net); blackup controls its **own, separate
Syncthing instance** for this (own home directory, own GUI/API, own port),
and a Syncthing the user already runs is left alone. On top of that,
blackup adds **pools**: one machine creates a pool from a folder and gets an
invite code. Whoever has the code joins, with a target folder of their own
choice. A machine can be in any number of pools.

A permanently running **hub** (for example a small VPS) connects devices
that are never online at the same time and backs up the pools, encrypted,
to a storage box with [borg](https://www.borgbackup.org); when something
goes wrong it reports via ntfy, mail or Uptime Kuma. Earlier states are
brought back with `blackup pool versions`/`pool restore`, also from the
laptop via the hub.

blackup is operated with the CLI or with a **GUI** (a tray icon and window
for the clients) that shows whether your pools are in sync and lets you
create and join pools, invite devices, browse versions and restore, and
check the hub's backups and alarms. The GUI is a client of the same local
daemon, so everything it does the CLI can do too.

**Status:** v0.7.0 (2026-12-29). Phases 1 to 4 are built and accepted: sync
pools and CLI, hub with history and statistics, backup with borg,
notifications, versions and restore, and the GUI. In daily use since
October 2026. Next: Phase 5, hardening and multi-pool polish (edge cases such
as flapping networks, conflict display, several pools in daily use).

## Docs

| You are | Read in this order |
|---|---|
| **New user** | this README (install, quick start) → [GUI](docs/gui.md), or the [command table](#commands) for the CLI → [getting files back](docs/backup.md#6-versions-and-restore) → [operation guide](docs/operation.md) (updates, troubleshooting) |
| **Hub operator** | [hub guide](docs/hub.md) (set up production, in order) → [backup and alarms](docs/backup.md) (sections 1–5, emergencies in 7) → [operation guide](docs/operation.md#2-updating) (updates) |
| **Developer** | [development guide](docs/development.md) → [architecture](docs/architecture.md) |

All pages:

| Page | What is in it |
|---|---|
| [docs/operation.md](docs/operation.md) | install variants, updates, `config.json` reference, running without systemd, troubleshooting, uninstalling |
| [docs/gui.md](docs/gui.md) | the GUI: tray, window, settings, files |
| [docs/hub.md](docs/hub.md) | setting up and running the hub |
| [docs/backup.md](docs/backup.md) | backup rules, notifications, versions and restore, borg emergencies |
| [docs/architecture.md](docs/architecture.md) | how blackup works inside (with diagrams) |
| [docs/development.md](docs/development.md) | toolchain, make targets, tests, CI, releases |

## Requirements

- Linux (release builds are for amd64), with systemd for the background
  service (without systemd see [running without systemd](docs/operation.md#4-running-without-systemd))
- Syncthing ≥ 2.0. Fedora: `sudo dnf install syncthing`. Debian and Ubuntu
  ship 1.x (too old): use Syncthing's own
  [apt repository](https://apt.syncthing.net) or its release binary (see
  [`syncthing_path`](docs/operation.md#3-configuration))
- `curl` for `scripts/install.sh`
- To build from source: Go ≥ 1.26 (`sudo dnf install golang`)
- Only on the hub: borg 1.4.5, which `scripts/hub/backup-setup.sh` sets up
  (see [docs/hub.md](docs/hub.md))

## Installation

On each client, one after another, from a checkout of this repository:

```bash
scripts/install.sh                 # latest release: daemon + GUI
scripts/install.sh --no-gui        # daemon only (headless client)
```

The script downloads the release with `curl` (no login needed), checks every file against
`SHA256SUMS`, installs `blackup` and `blackup-gui` (an AppImage, no root
needed) into `~/.local/bin` together with the menu entry, writes the systemd
user unit and (re)starts the daemon. On its first start the GUI adds an
autostart entry (tray icon only), which can be switched off in the GUI.

**Updating** is the same command: run `scripts/install.sh` again. It
replaces the files atomically, rewrites the unit and restarts the daemon.
The hub is installed and updated with `scripts/hub/setup.sh` instead, never
with `install.sh`, and it is updated first (see
[updating](docs/operation.md#2-updating)).

**From source** (daemon only, needs Go):

```bash
git clone https://github.com/masteradmin-ch/blackup.git
cd blackup
make install                       # ~/.local/bin/blackup + systemd user unit
systemctl --user enable --now blackup
blackup status
```

All options of `install.sh`, the installed files, a fully manual install
from the release assets, offline installs and starting the service without
a login: [docs/operation.md](docs/operation.md#1-installing).

## Quick start

On the first machine:

```bash
blackup pool create projekte --path ~/projects
```

Pass the printed code (`BLK1-…`) on privately (e.g. Signal). On every further machine:

```bash
blackup pool join 'BLK1-…' --path ~/projects
blackup pool show projekte
```

When all devices are in: `blackup pool close projekte`.

Without `--path` the pool lands in `~/blackup/<pool name>` (the setting
`default_pool_dir`); that folder must be empty or missing. **Caution:** if
`~/blackup` is already something else on this machine (for example your
checkout of this repository), always pass `--path` or set
[`default_pool_dir`](docs/operation.md#3-configuration) first. With `-` as
the code, `pool join` reads it from standard input, so it never shows up in
the shell history: `blackup pool join - --path ~/projects`.

## Commands

`<pool>` is the name, the ID or the start of the ID (at least 4 characters). If several
fit, the exact ID wins, then the name. New pools (`create`, `join`) therefore cannot have a
name that looks like a pool ID: 16 characters, only a to z and 2 to 7. If the pool you join
has such a name, choose another one with `--name`. A pool that already has one keeps it and
works as before; only if its name is the ID of another pool on this device does the name
mean that other pool. Then use its own ID (`blackup pool list --json` or the pool's page
in the window).

| Command | Effect |
|---|---|
| `blackup status` | service, Syncthing and all pools |
| `blackup pause [--for 1h\|--until 18:00]` / `resume` | stop syncing on this device for a while ([details](docs/operation.md#6-pausing)) |
| `blackup pool list` / `show <pool>` | overview / details including members |
| `blackup pool create <name> --path <folder>` | create a pool, print the code |
| `blackup pool join <code>\|- [--path <folder>] [--name <n>]` | join a pool (`-`: code from standard input; default folder `~/blackup/<pool>`; `--name`: other local name) |
| `blackup pool invite <pool>` | show the current code |
| `blackup pool open` / `close <pool>` | allow / block joining |
| `blackup pool leave <pool>` | leave (files stay) |
| `blackup pool remove <pool> <device>` | remove a device, the code is renewed |
| `blackup pool conflicts <pool>` | files changed on two devices at once; `… resolve` goes through them |
| `blackup pool ignores <pool> [add\|remove\|edit] …` | exclude list |
| `blackup pool set <pool> --keep-versions <duration>\|off` | retention of local versions (default 7 days, e.g. `14d`, `36h`) |
| `blackup pool pending <pool> [--device <device>]` | pending files (own or a member's) |
| `blackup pool history <pool> [--since …] [--device …] [--path …]` | change history (stored locally, not synchronized) |
| `blackup stats` / `blackup pool stats <pool>` | transfer statistics per peer / changes and sync state per pool |
| `blackup pool events <pool>` | the pool ledger, readable (never the secret) |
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
| `blackup completion bash\|zsh\|fish\|powershell` | print a shell completion script (setup: [docs/operation.md](docs/operation.md#16-shell-completion)) |
| `blackup version` | version of the binary |
| `blackup daemon` | run the background service in the foreground (systemd normally does that) |

All commands accept `--json`; `blackup <command> --help` shows all options.
Backup, notifications, versions and restore with options and recipes:
[docs/backup.md](docs/backup.md). The GUI offers the same functions:
[docs/gui.md](docs/gui.md).

## Hub and backup

For a permanently running node (e.g. on a VPS) that connects devices that
are never online at the same time and backs up the pools. It runs under a
service user of its own without `sudo`; the scripts run on your own machine
and set up the hub over SSH (instructions: [docs/hub.md](docs/hub.md), all
steps in order under
["Setting up production"](docs/hub.md#setting-up-production)):

- `scripts/hub/create-service-user.sh`: once, as an admin: service user,
  linger, firewall rule
- `scripts/hub/setup.sh`, `join.sh`, `remove.sh`: set up or update the
  instance, join a pool, tear down (as the service user)
- `scripts/hub/backup-setup.sh`: set up borg and Storage Box access, then
  `blackup backup enable <pool>` on the hub
- `scripts/hub/allow-restore.sh`: authorize a client for restores via the hub

What is backed up, notifications, restoring (with recipes) and emergency
access directly with borg: [docs/backup.md](docs/backup.md).

## How blackup treats your data

- **Joining never deletes anything.** The target folder may already contain
  files: identical ones are not transferred, missing ones are downloaded,
  local-only ones are uploaded, differing ones are treated as a conflict.
- **Conflicts:** the newer version keeps the original name, the older one stays
  as a `…sync-conflict-…` file (`blackup pool conflicts`).
- **Deleted/overwritten files** go by default for 7 days to `.stversions` in the pool folder (changeable per pool with `blackup pool set <pool> --keep-versions <duration>|off`).
- **Exclude list** (applies to all devices of the pool): by default
  `node_modules`, `.venv`, `venv`, `__pycache__`, `target`, `dist`, `build`,
  `.next`, caches and others. `.git` is synchronized.
- **The invite code is a key.** Whoever has it gets into the pool as long as it is open.

## Where blackup keeps its data

| What | Default location | With `BLACKUP_HOME` set |
|---|---|---|
| settings (`config.json`) | `~/.config/blackup/` | `$BLACKUP_HOME/` |
| state: `state.json`, Syncthing home `syncthing/`, pool control data `pools/`, history, `backup/`, `notify/`, `remote/`, `catalogue/` (0700) | `~/.local/state/blackup/` | `$BLACKUP_HOME/` |
| daemon socket `blackup.sock` | `$XDG_RUNTIME_DIR/` (usually `/run/user/<uid>`) if it is the user's private folder; else `/run/user/<uid>/` if it is the user's private folder, else the state folder | `$BLACKUP_HOME/` |
| GUI settings `gui.json` / `gui-state.json` | `~/.config/blackup/` / `~/.local/state/blackup/` | `$BLACKUP_HOME/gui/` |
| key for restores via the hub | `~/.ssh/blackup_restore` | `$BLACKUP_HOME/remote/id_ed25519` |
| restored files (`restore_dir`) | `~/blackup-restore/` | same, unless set in `config.json` |

`BLACKUP_HOME` is meant for tests and for several independent instances on
the same machine; the CLI, the GUI and the daemon must all see the same
value ([why](docs/operation.md#33-environment-variables)).

## Uninstalling

```bash
systemctl --user disable --now blackup
rm -f ~/.local/bin/blackup ~/.local/bin/blackup-gui ~/.config/systemd/user/blackup.service
systemctl --user daemon-reload
```

This leaves the pool folders and blackup's own state alone. The GUI's menu,
icon and autostart entries, the state, and what to do first (leave the
pools) are covered in
[docs/operation.md](docs/operation.md#7-uninstalling). From a checkout,
`make uninstall` removes the daemon and the unit only, not the GUI.

## Development

```bash
make lint test    # Go unit tests, shell and Python tests, linters, doc link check
make check        # lint, unit, GUI lint/unit and integration tests (before every merge)
```

Toolchain, [all make targets](docs/development.md#3-make-targets), the test
layers, CI, the release process and the documentation rules:
[docs/development.md](docs/development.md).

## License

[MIT](LICENSE). blackup starts Syncthing and borg as separate programs; they
keep their own licenses.
