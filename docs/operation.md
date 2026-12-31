# Operating blackup on a client

*Deutsch: [operation.de.md](operation.de.md)*

This guide is for whoever installs and looks after blackup on a client
machine: installing, updating, configuring, running without systemd, fixing
problems and removing it again. The hub is set up and updated with its own
scripts ([hub.md](hub.md)); backup and restore are in [backup.md](backup.md),
the GUI in [gui.md](gui.md).

Contents:

1. [Installing](#1-installing): `install.sh`, from source, by hand, offline, linger, shell completion
2. [Updating](#2-updating): clients, order with the hub, from v0.3 to v0.4
3. [Configuration](#3-configuration): `config.json` reference, environment variables
4. [Running without systemd](#4-running-without-systemd)
5. [Troubleshooting](#5-troubleshooting): logs, daemon start, connections, joins, pool errors, conflicts
6. [Pausing](#6-pausing): `pause` and `resume`, what stops, going back to an older version
7. [Uninstalling](#7-uninstalling)

## 1. Installing

### 1.1 With `install.sh`

The normal way for clients. It needs a checkout of this repository, `curl`
and `sha256sum`; no login and no root.

```bash
scripts/install.sh [--version vX.Y.Z] [--no-gui] [--no-service] [--from DIR] [--prefix DIR]
```

| Option | Effect |
|---|---|
| (none) | latest release, daemon and GUI |
| `--version v0.8.1` | a specific release tag |
| `--no-gui` | daemon only (headless client) |
| `--no-service` | do not touch the systemd unit and do not restart the daemon |
| `--from DIR` | take the release files from `DIR` instead of downloading them (offline, see 1.4) |
| `--prefix DIR` | install below `DIR` instead of `~/.local` (test installs). Implies `--no-service`, and the menu entry and icon go below `DIR/share` |

What it does, in this order:

1. downloads the release assets (or copies them from `--from`) and checks
   every file against `SHA256SUMS`; on a mismatch nothing is installed. This
   guards against broken or partial downloads, not against a compromised
   release, since the sums come from the same release;
2. replaces each file atomically (a running daemon keeps its old binary until
   it restarts);
3. writes the systemd user unit from the release's template, enables it on the
   first install (an update leaves a unit you disabled disabled) and restarts
   the daemon. Without a systemd user session it prints the command
   to restart the daemon yourself (see [section 4](#4-running-without-systemd));
4. says in its last lines what is missing: Syncthing 2 and, with the GUI,
   glibc 2.39. It installs all the same.

Default locations (the menu entry and icon follow `$XDG_DATA_HOME`, the unit
follows `$XDG_CONFIG_HOME`):

| File | What |
|---|---|
| `~/.local/bin/blackup` | daemon and CLI |
| `~/.local/bin/blackup-gui` | the GUI, an AppImage (not with `--no-gui`) |
| `~/.local/share/applications/blackup-gui.desktop` | menu entry "blackup" |
| `~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png` | its icon |
| `~/.config/systemd/user/blackup.service` | daemon unit (only where a systemd user session runs) |

On its first start the GUI also creates
`~/.config/autostart/blackup-gui.desktop` (start at login, tray only). Without
FUSE, as in containers, the menu entry starts the AppImage with
`APPIMAGE_EXTRACT_AND_RUN=1`. More on the GUI: [gui.md](gui.md).

### 1.2 From source

Builds and installs the daemon only (no GUI); needs Go ≥ 1.26 (the full
toolchain is in [development.md](development.md#1-toolchain)):

```bash
make install                         # ~/.local/bin/blackup + ~/.config/systemd/user/blackup.service
systemctl --user enable --now blackup
```

`PREFIX=…` and `UNITDIR=…` change the two target folders. `make install`
does not restart a running daemon: after an update run
`systemctl --user restart blackup`.

### 1.3 By hand from the release

Every release (tag `v*`) carries these assets:

| Asset | What |
|---|---|
| `blackup-linux-amd64` | daemon and CLI |
| `blackup-gui-linux-amd64.AppImage` | the GUI |
| `blackup.service.in` | systemd user unit template (`@BINDIR@` = folder of the binary) |
| `blackup-gui.desktop.in`, `blackup-gui.png` | menu entry template and icon |
| `SHA256SUMS` | sums of the five files above |
| `blackup-linux-amd64.sha256` | sum of the daemon alone |

Without a checkout you can fetch `install.sh` itself and use it as in 1.1:

```bash
curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/v0.8.1/scripts/install.sh
bash install.sh --version v0.8.1
```

Or do its steps by hand (daemon only):

```bash
mkdir -p ~/blackup-release && cd ~/blackup-release
gh release download v0.8.1 -R masteradmin-ch/blackup
sha256sum -c SHA256SUMS                              # every line must say OK
install -Dm755 blackup-linux-amd64 ~/.local/bin/blackup
mkdir -p ~/.config/systemd/user
sed "s|@BINDIR@|$HOME/.local/bin|" blackup.service.in > ~/.config/systemd/user/blackup.service
systemctl --user daemon-reload
systemctl --user enable --now blackup
blackup version && blackup status
```

### 1.4 Offline

Download the assets on another machine (from the release page, or with
`gh release download <tag> -R masteradmin-ch/blackup -D <dir>`), copy the folder over and run
`scripts/install.sh --from <dir>` there. `--from` needs every file the
install uses plus `SHA256SUMS` (with `--no-gui` only the daemon, the unit
template and `SHA256SUMS`).

### 1.5 Running without a login

A systemd user service stops when you log out. To keep blackup running
(always-on machines, hubs):

```bash
sudo loginctl enable-linger $USER
```

### 1.6 Shell completion

`blackup completion <shell>` prints a completion script for `bash`, `zsh`,
`fish` or `powershell`. For bash (with the `bash-completion` package):

```bash
mkdir -p ~/.local/share/bash-completion/completions
blackup completion bash > ~/.local/share/bash-completion/completions/blackup
```

`blackup completion <shell> --help` explains the other shells.

## 2. Updating

### 2.1 Clients

From v0.6 on:

```bash
blackup update                       # --yes does not ask
```

It downloads the latest release, checks every file against the release's
checksums, replaces the installed files the way `install.sh` does and restarts
the daemon. What ran before runs again; a stopped daemon stays stopped. If the
new version does not answer within a minute, the old files and `config.json`
come back, the old version runs again, and the command ends with status 1 and
the reason. `Ctrl-C` stops it only until the first file has been replaced.
An update installed while [paused](#6-pausing) does not show whether Syncthing
starts; that shows when you resume.

It refuses, and changes nothing, when blackup was not installed by `install.sh`
(a build in a checkout, a package, the hub), when the running daemon is another program
than the installed one, and for development builds. There is no way back to an
older version with it (by hand: [6.6](#66-going-back-to-a-version-without-pause)). Should the machine lose power during the update, run
`blackup update` once more: it finishes the update or goes back, and starts the
daemon if it was running. If `config.json` was put back, the
replaced one is kept in `~/.local/state/blackup/update/config-replaced-<time>.json`.

To get to v0.6 itself, or as another way, run the install again; it replaces
the files, rewrites the unit and restarts the daemon:

```bash
scripts/install.sh                   # or: --version vX.Y.Z, --no-gui as before
```

With `make install`, pull, run `make install` again and then
`systemctl --user restart blackup`. Pool folders, settings and state are
never touched by an update.

blackup looks for a new release once a day (and on `blackup update --check`) and
says so in `blackup status`. It asks GitHub's public API without a login and sends
nothing about this device; GitHub sees its IP address, as with any request.
Without a connection it stays silent and keeps the last result. Switch it off with
`blackup update --auto-check off`.

### 2.2 Order: the hub first, then the clients one by one

1. **Hub:** in your checkout, switch to the new tag and run the hub's setup
   again with the same options as before. `setup.sh` builds blackup from the
   checked-out tree (needs Go), so the tag must be checked out:

   ```bash
   git fetch --tags && git checkout v0.8.1
   scripts/hub/setup.sh <service-user>@<hub> [--jump <host>]
   git checkout main
   ```

   It replaces the binaries and the unit and restarts the service; details
   in [hub.md, section 5](hub.md#5-updating-blackup-and-syncthing).
2. **Clients**, one after another, with "Update now" in the window
   ("Settings", "Updates") or `blackup update` (2.1). Check
   each with `blackup version` and `blackup status` before the next.

Devices with different versions keep syncing while you go round. What a
version gap looks like:

| Situation | What you see |
|---|---|
| a client is newer than the hub | features the old hub lacks answer "the hub runs an older blackup without this feature; update blackup on the hub" (code `hub_unsupported`), for example changing hub backup settings from a client |
| the GUI is newer than the daemon on the same device | the GUI says "blackup is older than this window"; an update replaces both together, so this only happens after a partial update |

### 2.3 From v0.3 to v0.4

- **Hub first** as in 2.2. Changing the hub's backup settings from a client
  is new in v0.4 and stays off until the hub allows it
  ([backup.md, section 4.1](backup.md#41-changing-hub-backup-settings-from-a-client)).
- **Clients installed by hand from v0.3.0** (the old README recipe) can
  switch to `scripts/install.sh` directly: it uses the same paths
  (`~/.local/bin/blackup`, `~/.config/systemd/user/blackup.service`) and
  overwrites them. Add `--no-gui` if the device should stay without the GUI.
- **The unit did not change** between v0.3.0 and v0.4.0, so no separate unit
  step is needed (`install.sh` rewrites it anyway).

## 3. Configuration

blackup works without a configuration file. Settings live in
`~/.config/blackup/config.json` (with `BLACKUP_HOME`: `$BLACKUP_HOME/config.json`),
a JSON object; a missing key means "default".

- The daemon reads the file only at start. **Stop the daemon, edit, start
  it again:** the daemon itself writes the file when you run
  `blackup device name …` or `blackup device addresses …`, and would
  overwrite edits made while it runs.
- Unknown keys are an error and the daemon does not start (so a typo never
  falls back to a default silently). The folder settings
  (`default_pool_dir`, `restore_dir`) must be absolute paths; `~` is not
  expanded. The program settings (`syncthing_path`, `borg_path`,
  `ssh_path`) may also be a bare name looked up in `PATH`.

Example (a device whose own pools live under `~/sync`, with Syncthing from
`~/.local/bin`):

```json
{
  "device_name": "laptop",
  "syncthing_path": "/home/you/.local/bin/syncthing",
  "default_pool_dir": "/home/you/sync"
}
```

### 3.1 Settings

| Key | Default | Meaning |
|---|---|---|
| `device_name` | host name | name shown to the other members; set it with `blackup device name <name>` |
| `syncthing_path` | `syncthing` (from `PATH`) | the Syncthing binary (≥ 2.0). Set an absolute path when Syncthing is not in the service's `PATH` or the distribution's package is too old |
| `listen_addresses` | `["default"]` | where blackup's Syncthing listens; `default` is TCP and QUIC on port 22000 plus relays. Another port, for example when 22000 is taken: `["tcp://:22100", "quic://:22100", "dynamic+https://relays.syncthing.net/endpoint"]` |
| `announce_addresses` | none | fixed addresses this device announces to its pools (`tcp://host:port`, `quic://host:port`); set with `blackup device addresses set …` |
| `peer_addresses` | none | per device ID, the only addresses used to reach that device, replacing announced addresses and discovery for it, e.g. `{"<device-id>": ["tcp://203.0.113.5:22000"]}` |
| `disable_global_discovery` | `false` | do not use Syncthing's global discovery servers |
| `disable_local_discovery` | `false` | do not announce or look for devices on the local network |
| `disable_relays` | `false` | never connect through Syncthing relays |
| `disable_nat` | `false` | no UPnP/NAT-PMP port mapping |
| `default_pool_dir` | `~/blackup` | parent folder for `pool join` without `--path` (the pool goes to `<default_pool_dir>/<pool name>`, which must be empty or missing) |
| `restore_dir` | `~/blackup-restore` | default target of `pool restore` without `--to`/`--in-place`/`--beside` |
| `borg_path` | `borg` | the borg binary (backups, normally only on the hub) |
| `ssh_path` | `ssh` | the ssh binary used for borg and for asking the hub |
| `update_check` | `true` | look for a new release once a day; set it with `blackup update --auto-check on\|off` |

### 3.2 Timing knobs

These exist for the tests and should normally stay unset. Values are in
seconds.

| Key | Default | What it times |
|---|---|---|
| `reconcile_interval_s` | 30 | how often the daemon compares pools with Syncthing (changes also trigger it at once) |
| `fs_watcher_delay_s` | 10 | Syncthing's delay before scanning a changed folder |
| `reconnect_interval_s` | Syncthing's own | how often Syncthing retries a lost connection |
| `join_probe_timeout_s` | 60 | how long a member waits for a join offer from an unknown device |
| `join_ban_s` | 600 | how long a device with an invalid join offer is blocked |
| `join_reject_after_s` | 120 | after this long without admission a join shows `rejected` |
| `leave_notify_timeout_s` | 604800 (7 days) | how long a leaving device waits until a member has seen its `left` |
| `removal_notice_s` | 604800 (7 days) | how long a removal known only from another member's notice stays provisional |
| `stats_interval_s` | 60 | sampling interval of the transfer statistics |
| `backup_tick_s` | 60 | how often the backup scheduler decides |
| `notify_tick_s` | 60 | how often alarms are checked and sent |

### 3.3 Environment variables

| Variable | Effect |
|---|---|
| `BLACKUP_HOME` | puts configuration, state and socket below one folder (tests, several instances on one machine); see the [file table](guide/files-and-folders.md#the-files-of-blackup-itself) |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME` | move `~/.config` and `~/.local/state` as usual (ignored when `BLACKUP_HOME` is set) |
| `XDG_RUNTIME_DIR` | folder of the daemon socket `blackup.sock`; without it `/run/user/<uid>` if usable, else the state folder (see below) |
| `BLACKUP_LOG_LEVEL=debug` | more detail in the daemon log |

**Where the socket is.** The daemon listens on `blackup.sock` in
`$XDG_RUNTIME_DIR` when it is set, absolute and a real folder (no symlink)
of the own user without group or other permissions; otherwise in
`/run/user/<uid>` when that passes the same checks; otherwise in the state
folder. The CLI
and the GUI try, in this order, that socket, the one in `/run/user/<uid>`
(same checks) and the one in the state folder, and take the first that is a
socket of the own user and answers; a missing socket or one of another user
is skipped without connecting. If none answers, the first socket counts
("not running"), unless it exists but is not a socket of the own user: then
the CLI stops with "socket … belongs to another user" or "… is not a
socket" and never connects to it. So a daemon started without `XDG_RUNTIME_DIR`
(e.g. `sudo -u`, a container, a tmux hook) and a GUI in a desktop session
that has it find each other. With `BLACKUP_HOME` there is exactly one
socket, `$BLACKUP_HOME/blackup.sock`: **the daemon, the CLI and the GUI must
see the same `BLACKUP_HOME`**, or the CLI reports "blackup daemon is not
running" and the GUI shows a grey tray icon although the daemon runs.

## 4. Running without systemd

In containers or on systems without a systemd user session the daemon is
started by hand or by a login hook; `install.sh` then skips the unit and
prints a restart command. The daemon writes its log to standard error.

```bash
mkdir -p ~/.local/state/blackup
nohup setsid ~/.local/bin/blackup daemon >>~/.local/state/blackup/daemon.log 2>&1 &
```

Starting it twice is harmless: the second daemon finds the first one's lock
(`daemon.lock` in the state folder) and exits with "another blackup daemon is
already running". To restart after an update, stop the old one first:

```bash
pkill -u "$(id -u)" -f "^$HOME/.local/bin/blackup daemon"
```

The GUI can also start it ("Start blackup"); it writes the same
`~/.local/state/blackup/daemon.log`.

**Start at login.** Any hook that runs once per session works: a desktop
autostart entry, `~/.profile`, or (as on a container that has no desktop
login) a tmux hook. Example script `~/.local/bin/blackup-autostart`:

```sh
#!/bin/sh
# Start the blackup daemon unless it already runs.
# Use the same socket folder as the desktop session.
[ -z "$XDG_RUNTIME_DIR" ] && [ -d "/run/user/$(id -u)" ] && export XDG_RUNTIME_DIR="/run/user/$(id -u)"
~/.local/bin/blackup status >/dev/null 2>&1 && exit 0
mkdir -p ~/.local/state/blackup
exec nohup ~/.local/bin/blackup daemon >>"$HOME/.local/state/blackup/daemon.log" 2>&1
```

and in `~/.tmux.conf`: `run-shell -b "$HOME/.local/bin/blackup-autostart"`.

On a systemd host without linger, `/run/user/<uid>` exists only while the
user has a session, and a daemon that listens there loses its socket when
logind removes the folder at logout (the CLI then says "not running" while
the old daemon still holds its lock): enable linger
(`loginctl enable-linger`) or start the daemon inside the session.

The script sets `XDG_RUNTIME_DIR` so the daemon uses the same socket as a GUI
in the desktop session. That is no longer required (CLI and GUI find the
daemon in either place, [3.3](#33-environment-variables)) but harmless.

## 5. Troubleshooting

*Step by step: [Start here when something is wrong](guide/something-is-wrong.md)*

### 5.1 Where the logs are

| How the daemon runs | Log |
|---|---|
| systemd user unit | `journalctl --user -u blackup` (`-f` to follow, `-b` since boot) |
| by hand, or from the GUI where no unit is installed | `~/.local/state/blackup/daemon.log` (or wherever you redirected it) |

Syncthing's own warnings appear in the same log (`component=syncthing`). For
more detail set `BLACKUP_LOG_LEVEL=debug`: with systemd via
`systemctl --user edit blackup`, adding

```ini
[Service]
Environment=BLACKUP_LOG_LEVEL=debug
```

then `systemctl --user restart blackup`.

First look: `blackup status` (daemon, Syncthing, every pool, with problems
listed below the table) and `blackup pool show <pool>` (members, sync state
per member, errors).

### 5.2 The daemon does not start or cannot be reached

*Step by step: [blackup does not start](guide/does-not-start.md)*

| Message | Cause and fix |
|---|---|
| `blackup daemon is not running — start it with …` | the daemon is down, or the CLI looks for the socket in another place (different `BLACKUP_HOME`, or the daemon runs as another user; see [3.3](#33-environment-variables)). `systemctl --user status blackup` shows which |
| `blackup daemon is still starting, try again in a moment` | Syncthing is coming up (up to 90 s); wait |
| `cannot run syncthing: … (install Syncthing …)` | Syncthing is missing or not in the service's `PATH`: install it or set `syncthing_path` |
| `syncthing v1.… is too old, need v2.x or newer` | install Syncthing ≥ 2.0 (Debian and Ubuntu packages are 1.x; use Syncthing's apt repository or its release binary with `syncthing_path`) |
| `another blackup daemon is already running for this BLACKUP_HOME` | a second start; nothing to do. Under systemd and by hand at the same time: stop the hand-started one |
| `…/config.json: json: unknown field "…"` | a typo in `config.json` ([section 3](#3-configuration)), or an older version than the one that wrote it: before going back to a version before v0.6, run `blackup update --auto-check on`, or remove `update_check` from the file |
| `default_pool_dir must be an absolute path` (or `restore_dir`) | use a full path, no `~` |
| `syncthing GUI socket path … is too long` | the state folder path is too long for a Unix socket; use a shorter `BLACKUP_HOME` |

If the daemon fails to start during an install, `install.sh` stops with
"daemon failed to start, see: journalctl --user -u blackup". The files are
installed by then: fix the cause and run `systemctl --user restart blackup`.

### 5.3 Devices do not connect

*Step by step: [Devices do not find each other](guide/devices-do-not-connect.md)*

- **Port taken.** blackup's Syncthing listens on 22000 by default, the same
  port as a Syncthing you may run yourself. Check with
  `ss -tulpn | grep 22000`, and look for listen errors in the log. Move
  blackup to another port with `listen_addresses` ([3.1](#31-settings)).
  Without an open port devices still find each other through relays, only
  slower.
- **Firewall.** For direct connections TCP and UDP of the listen port must
  be reachable on at least one side of each pair.
- **Fixed addresses.** A device with a fixed public address (like a hub)
  announces it with `blackup device addresses set tcp://… quic://…`, so the
  others reach it even when discovery fails; `peer_addresses` overrides
  this locally.
- `blackup stats` shows per device when data last flowed;
  `blackup pool pending <pool> --device <device>` what a member still lacks.

### 5.4 A join stays "waiting-for-member" or becomes "rejected"

*Step by step: [Joining does not finish](guide/joining-does-not-finish.md)*

A join needs a member that is online, a valid current invite code and an
open pool. `blackup pool show <pool>` on the joining device explains the
state.

- **waiting-for-member**: no member was reachable yet. Bring a member
  online; the join completes by itself.
- **rejected**: a member was reachable but did not admit this device. The
  code may be outdated (it is renewed after every `pool remove`), the pool
  may be closed, or this device is blocked for 10 minutes after an invalid
  attempt. The join keeps being offered: if the pool was only closed, a
  member opens it (`blackup pool open <pool>`) and the join completes by
  itself, at the latest once the 10-minute block is over. With an outdated
  code: get the current one on a member (`blackup pool invite <pool>`), then
  on this device `blackup pool leave <pool>` and join again with the new
  code.
- **sync-waiting** (status `member`, 0 %) right after the join: this device
  was admitted, but the other members' list of the pool's files has not
  arrived yet. It ends by itself once the list arrives (the pool then shows
  syncing), or once a member has been online and sharing the pool for 20 s
  since the join, over one connection, without sending one (the pool is
  empty; a first look long after the join therefore shows the pool in sync
  right away). It stays while no other member is online. Until then the
  backup does not count the pool as complete.
- `pool "…" is still known here (status: …); run 'blackup pool leave …' first`:
  this device still has an entry for the pool (for example after a removal);
  leave it, then join.

### 5.5 A pool shows an error

*Step by step: [A pool shows an error](guide/pool-error.md)*

`blackup status`, `pool list` and `pool show` list pool problems; the daemon
logs each one once when it appears and once when it goes away.

| What you see (state or message under "Problems:") | Meaning | What to do |
|---|---|---|
| `cannot read pool ledger; leaving its Syncthing folders as they are: …` or `stored invite is unreadable; …` (the pool is *held*) | the pool's control data (ledger or invite code) cannot be read, often because the control folder is not synced yet. blackup leaves the pool's Syncthing folders untouched until it is readable again, so nothing gets lost | usually it clears up once a member is online and the control folder has synced. If it stays, check the log for the reason |
| `own pool log is missing or behind, appends are refused: …` | this device's own ledger file in `pools/<pool-id>/log/<device-id>.jsonl` was deleted or cut short. blackup refuses to write to it, because a restarted log would replace the complete copy on every member | copy that file from the member whose copy is most complete (highest `seq` in its last line), with the daemon stopped, or leave the pool. Never use an older backup of it. Background: [architecture.md, section 4](architecture.md#4-joining-as-a-sequence) |
| `pool paused: …` | the pool folder now overlaps another pool or a protected folder (for example a symlink was re-pointed), so blackup paused just this folder | undo the overlap; the folder resumes by itself |
| `cannot keep ignored files of "…": …` | a folder was deleted, renamed or moved on another device, and the ignored files in it cannot be moved aside here; the reason follows. The folder stays, the rest of the pool goes on syncing | fix the reason (usually permissions, or something mounted in the folder); blackup tries again every 10 minutes. Or move what you need out of the folder and delete it here. Details: [A deleted folder stays](guide/states-and-messages.md#a-deleted-folder-stays) |
| `"…" was deleted on another device but stays here: …` | Syncthing reports ignored files in the folder, and blackup finds none to move | move what you need out of the folder and delete it here |
| `files that were moved aside are not safe yet: …` | some of them have names like versions, for which Syncthing's cleanup may delete them, and could not be renamed; blackup tries again every 10 minutes | copy `.stversions/.blackup-ignored` to a place outside the pool |
| state `removed (provisional)` | another member reported that this device was removed; the pool log has not confirmed it yet, and syncing stays stopped | wait: it becomes final, or goes back to member if the removal lost against a concurrent change. `blackup pool leave <pool>` would forget the pool without telling the other members; the files stay |

### 5.6 Conflicts

When two devices changed the same file before they synced, blackup keeps both
versions. The newer one is **in use** under the file's name, the **other
version** lies next to it as `<name>.sync-conflict-<date>-<time>-<device>.<ext>`
until somebody decides. blackup never deletes it. `<device>` is the device whose
version is in use, not the one the other version comes from; the list names it,
as long as the file has not changed since.

```bash
blackup pool conflicts <pool>                  # one entry per file, with the commands to go on
blackup pool conflicts <pool> resolve          # go through them one by one
blackup pool conflicts <pool> show <version>   # the differences between both versions
blackup pool conflicts <pool> resolve <version>... --keep current|copy
blackup pool conflicts <pool> resolve --all --keep current        # every file
blackup pool conflicts <pool> resolve --under github/ --keep copy # every file below a folder
```

**One by one:** on a terminal, `resolve` without further arguments shows file by
file and asks: `k` keeps the version in use, `o` uses the other one (with several
it asks which), `d` shows the differences, `s` skips the file, `q` leaves. Nothing
changes without an answer.

**At once:** `<version>` is the path of the other version as the list prints it.
`--keep current` keeps the version in use, `--keep copy` puts the other one in
its place. `--all` and `--under` ask first, name the number of files and need
`--yes` without a terminal; named versions are decided without asking.
`--under .` means every file; when nothing lies below the folder, `resolve`
prints `no conflicts below <folder>` and exits with 1.

The version that is not used is moved into `.stversions` (the other version
under its own name, a replaced file under its name) and kept there as long as
the pool keeps versions (by default 7 days, see `pool set --keep-versions`).
`blackup pool versions <pool> <file>` lists them with the file's own versions
(marked `other version <name>`); `blackup pool restore` brings such a version back
next to the file, never over it. With version keeping set to `off` (`0`),
`.stversions` is never cleaned up, so those files stay until you remove them
yourself.

`show` prints the differences (3 lines of context) when both sides are text files
of at most 1 MiB and 50000 lines. It says when both versions are identical;
comparing huge files is given up after 5 seconds.

**Results:** `resolve` checks size and modification time of both versions against
the list it just fetched. Each line reads `resolved  <version>` or
`skipped   <version>: <reason>`, followed by `N resolved, M skipped`; the exit code
is 1 if anything was skipped, and `--json` prints the result. Reasons: the file
changed in the meantime (`changed`), the version no longer exists (`not_found`) or
is not a regular file (`not_regular`), a bulk `--keep copy` met a file with several
other versions (`ambiguous`), or a move failed (`error`). More than 1000 versions
(or about 900 KiB of request) are sent in several requests; if a later one fails,
the rest is listed as `skipped: not sent`. Syncthing's own files (for example
`.stignore.sync-conflict-…`) are never listed. You can also delete the other
version by hand; the deletion syncs to all members. The GUI marks pools with
conflicts orange and notifies about new ones.

**Git repositories in a pool** need two global Git settings on every device,
otherwise Git keeps rewriting `.git/index` and the devices produce conflicts of
it: `core.checkStat = minimal` and `core.trustctime = false`.
`blackup device git-settings` shows whether they are set, `--apply` sets them in
the global Git config of your user. blackup never sets them on its own.

Overwritten and deleted files are not conflicts: they are in `.stversions`
(by default for 7 days, see `pool set --keep-versions`) and, with a hub backup, in the archives
([backup.md, section 6](backup.md#6-versions-and-restore)).

### 5.7 GUI

*Step by step: [Tray icon and window](guide/tray-and-window.md)*

GNOME tray icon, "blackup is older than this window", an AppImage that does not start:
[gui.md, Troubleshooting](gui.md#troubleshooting). A grey tray icon while the
daemon runs means the GUI looks for the socket elsewhere
([3.3](#33-environment-variables)).

### 5.8 Earlier versions

*Step by step: [Earlier versions are missing](guide/versions-missing.md)*

How to browse and restore: [backup.md, section 6](backup.md#6-versions-and-restore).

`pool browse` writes one line on standard error if its list is not complete
or current. The window says the same in a notice on the tab "Earlier versions";
its title is named below the line:

| Line | What to do |
|---|---|
| `no hub is set up, so only what is kept on this device is listed; …`<br>window: "No hub is set up" | set the hub: `blackup backup remote set <hub>`. A device that never asked it also has to be authorized and know the hub's host key ([hub.md, section 8.2](hub.md#82-authorizing-clients-for-restores)) |
| `the hub runs an older blackup and does not list its versions; …`<br>window: "The hub runs an older blackup" | update the hub first ([hub.md, section 5](hub.md#5-updating-blackup-and-syncthing)) |
| `the hub does not answer; …` or `the hub gave no answer in time; …`<br>window: "The hub cannot be reached", "The hub took too long to answer" | try again later; a list fetched before stays usable. If it never worked, authorize this device and confirm the hub's host key ([hub.md, section 8.2](hub.md#82-authorizing-clients-for-restores)) |
| `the hub's list is too large to fetch; …`<br>window: "The hub's list is too large", "The hub's new list is too large to fetch" | ask for single paths with `blackup pool versions <pool> <path>` |
| `the hub refused to send its list; …`<br>window: "The hub did not send its list", "The hub did not send its new list" | a busy hub reads like this, too: try again in a minute. If it stays, look at the [log](#51-where-the-logs-are), here and on the hub |
| `the hub's list cannot be read; …`<br>window: "The hub's list cannot be read", "The hub's new list cannot be read" | bring this device and the hub to the same release |
| `the list is incomplete, more versions may exist; …`<br>window: "This list is not complete" | a backup has no file list or something in the pool's `.stversions` cannot be read. Right after an update or a restart of the device that makes the backup it is normal: the list is compared with the repository first, once no backup runs. If that fails (its log says `cannot list the archives for the catalogue`), the next backup does it. Otherwise, on the device that makes the backup: `blackup backup reindex <pool>`; `blackup pool versions <pool> .` names the backups concerned ("not in the local index"). If the note stays after that, check the permissions in `.stversions`. On a client: do the same on the hub, and check `.stversions` on this device, too |
| `some paths are too long to be listed; the backup has them`<br>window: "This list is not complete" | a path or link target is over the limits ([backup.md](backup.md)); the log of the device that makes the backup says `files are missing in the catalogue`. Nothing is lost, but blackup's own restore does not write such paths either: only `borg` itself gets them out (`blackup backup env <pool>` shows how to point it at the repository, see [backup.md](backup.md)). To have it listed, shorten the path; once no backup has the long one any more, `blackup backup reindex <pool>` clears the note |

`error: the running daemon is older; restart it`: the `blackup` program was
replaced, but the daemon still runs the old one. `systemctl --user restart
blackup`.

**Files** (below the state folder, `~/.local/state/blackup/`, or
`$BLACKUP_HOME`):

| Location | Content |
|---|---|
| `catalogue/<pool-id>.json` | on a client: the copy of the hub's list of earlier versions |
| `backup/catalogue/<pool-id>.cat` | on the device that makes the backup: the merged list of all its backups |

Both hold names, sizes and times, including those of deleted files, but no
contents, and grow with the number of different file versions. Both are safe
to delete with the daemon stopped: the copy is fetched again with the next
`pool browse` (which needs the hub), the catalogue is built again from the
archive index (and counts as incomplete until it has been compared with the
repository, soon after the start). The copy is
also deleted when the hub setting changes or the pool is left.

In a pool folder, `.stversions/.blackup-restore-*` are working folders of a
running `--beside` restore. blackup removes them itself; what a crash leaves
behind goes at the next start of the daemon. `.stversions/.blackup-ignored`
holds ignored files whose folder was deleted on another device. Leave it alone:
they may be the only copies, and blackup deletes them after the pool's
`--keep-versions`, or after 7 days if that is off
([Files that are not synced](guide/ignored-files.md#where-the-files-are-and-for-how-long)).

## 6. Pausing

```bash
blackup pause                  # until you resume
blackup pause --for 1h         # for a while: 90m, 1h30m, 8h
blackup pause --until 06:00    # until this local time, the next one
blackup resume
```

A pause stops syncing on **this device**: all pools, both directions. blackup
stops its Syncthing completely and starts it again on resume or when the time
is up. The files stay usable; what changed in between, here or elsewhere, is
synced afterwards as after being offline, and a file changed on two devices
becomes a [conflict](#56-conflicts) as usual.

```
$ blackup pause --for 1h
Paused until 14:30.
Resume with: blackup resume

$ blackup status
Paused until 14:30.
Resume with: blackup resume

Device:    desktop (…)
Version:   blackup v0.8.1
Syncthing: v2.2.0 stopped while paused

NAME      STATUS  STATE   MEMBERS  ONLINE  SYNCED  UP-TO-DATE  PATH
Projects  member  paused  2        0       -       -           /home/you/projects
```

(Example.) While paused this device hears nobody: `ONLINE` is 0, `SYNCED` and
`UP-TO-DATE` are `-`, and `pool show` marks the others' sync state with `?`.
With `--json` the counts are 0; `state` tells that they are not known.
Conflicts are not counted again until you resume.

`--for` and `--until` exclude each other. A second `pause` replaces the end,
`resume` without a pause does nothing, and `--json` prints `paused`,
`paused_since` and `paused_until`. The pause survives a restart of the daemon or
the machine and an update. An end that passed while the machine was off or
asleep takes effect within a minute of the next start or wake-up.

Pausing is meant for saving battery, for example on the road: measured on an
idle machine with its pool of 20,000 files in sync, blackup and Syncthing
together lose nearly all of their CPU time (98 %) and wake-ups (99 %). Battery
time itself was not measured.

### 6.1 What is refused while paused

Everything that needs the other devices: `pool create`, `join`, `invite`,
`open`, `close`, `leave`, `remove` and `pending`, choosing a conflict version
(`pool conflicts … resolve`), `device name <name>` and `device addresses
set|clear`, `notify stale` and `backup run`. They end with status 2 and

```
error: syncing is paused on this device; resume it first
```

Reading (`status`, `pool list`, `show`, `history`, `events`, `conflicts`,
`stats`), `pool versions`, `pool browse`, `pool restore`, `pool set`, the exclude list and the
other notification settings keep working. New exclusions apply before Syncthing scans
again; if the pool folder's `.stignore` was not the list blackup wrote, it is
first copied to `ignore-backups/` in the state folder. If the list cannot be
written there, the command says so: it is saved then, but does not hold yet.
Repair the cause before you resume.

### 6.2 What keeps running

Alarms and reminders, the disk space check, the Kuma push, the update check and
a borg backup that is already under way.

- **Backups wait.** No new backup of this device starts while it is paused,
  because blackup does not see changes then. `backup status` says "syncing is
  paused"; due backups follow after resuming. Waiting raises no "backup is
  failing" alarm; an alarm raised before stays.
- **Forgotten pause.** After 24 hours an ordinary alarm is raised,
  `Syncing on <device> has been paused for over 24 hours`. It is sent through the channels
  set up on this device (Kuma turns to down), shows in `blackup status`, and
  resolves once Syncthing runs again after you resume.
- **"Not seen" hints** ([backup.md, section 5](backup.md#5-notifications)) stay
  as they are while paused, until Syncthing runs again and for 10 minutes after.

The other devices see this one as offline; they are not told that it is paused.
A **hub** is paused only on its own command line
([hub.md, section 6](hub.md#pausing-the-hub)).

### 6.3 Resuming

`blackup resume` waits up to 10 s for Syncthing. It answers `Resumed.`, or
`Resumed. Syncthing is still starting, see: blackup status`, or

```
Resumed, but Syncthing did not start: syncthing keeps exiting (last error: exit status 1)
blackup keeps trying, see: blackup status
```

(Likewise `pause` adds "Syncthing is still stopping." if it takes longer.)

### 6.4 If Syncthing does not start again

The daemon keeps running and tries again every 30 s. `status` shows Syncthing as
not running with the reason, pools show `unknown`, and the GUI's overall state
is a problem. The actions of 6.1 are refused with
`Syncthing does not start: <reason>` (while it is still starting: `Syncthing is
still starting, try again shortly`). Look at the [log](#51-where-the-logs-are)
and fix the cause; nothing else is needed. `blackup pause` ends the attempts.

After 10 minutes without Syncthing an alarm is raised,
`Syncing on <device> has not started again after a pause`. It goes the same ways as the one for a
forgotten pause, names no reason, and resolves when Syncthing runs; pausing
again does not resolve it.

### 6.5 After a restart while paused

The daemon starts without Syncthing and answers at once. Syncthing is first
started, and its device identity checked, when the pause ends.

### 6.6 Going back to a version without pause

Versions before v0.7.0 know nothing of the pause and simply sync. Two things
would stay behind, so **resume first**, with the newer version still installed:

```bash
blackup resume                 # daemon not running, for example after a crash: start it first
blackup notify status          # wait until the pause alarms are gone (within a minute)
```

- The stored pause (`pause.json` in the state folder) stays, and the next
  update to v0.7.0 or newer would pause the device again.
- A raised "paused for over 24 hours" or "not started again after a pause" alarm
  is never resolved by the older version; it can only be marked as read.

If you already went back: `blackup notify ack <id>` for the alarm, and delete
`~/.local/state/blackup/pause.json` before the next update.

## 7. Uninstalling

**First leave the pools**, so the other members do not keep waiting for this
device: `blackup pool leave <pool>` for each pool, and keep the daemon
running until `blackup pool list` no longer shows them (a leave completes
once a member has seen it). Otherwise remove the device later on a member
with `blackup pool remove <pool> <device>`. If this device may
restore via a hub, withdraw that on the hub side
(`scripts/hub/allow-restore.sh <hub> --client <client> --remove`, see
[hub.md, section 8.4](hub.md#84-withdrawing-access)).

**Programs and unit.** Quit the GUI first (tray menu), then:

```bash
systemctl --user disable --now blackup
rm -f ~/.local/bin/blackup ~/.local/bin/blackup-gui \
  ~/.config/systemd/user/blackup.service \
  ~/.local/share/applications/blackup-gui.desktop \
  ~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png \
  ~/.config/autostart/blackup-gui.desktop
systemctl --user daemon-reload
```

These are the default locations (XDG folders as in [1.1](#11-with-installsh)).
Without systemd, stop the daemon with `pkill` instead (section 4) and remove
your login hook. `make uninstall` covers only the daemon binary and the
unit.

**blackup's own state** (optional, for a fresh start):

```bash
rm -rf ~/.config/blackup ~/.local/state/blackup      # or: rm -rf "$BLACKUP_HOME"
rm -f ~/.ssh/blackup_restore ~/.ssh/blackup_restore.pub
```

This deletes the settings (including `gui.json`), the GUI's `gui-state.json`,
the history and statistics, and blackup's Syncthing instance with its
identity: if you install again, the device has a new device ID and has to
join its pools again with a fresh code.

**What stays** in any case: the pool folders with their files (including
`.stversions` and conflict copies), restored files in `~/blackup-restore`,
and Syncthing itself if you installed it from your distribution.
