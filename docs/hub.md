# Setting up and operating the hub

*Deutsch: [hub.de.md](hub.de.md)*

This page is for whoever runs the hub: the always-on member that keeps a copy
of every pool, backs the pools up with borg and lets clients restore from it.
Read it top to bottom when you set up a hub. ["Setting up
production"](#setting-up-production) lists every step in order; the
sections after it explain each step. The backup rules, the alarms and the
restore recipes are in [`backup.md`](backup.md). Upgrading all devices,
including the hub, is in [`operation.md`](operation.md).

> **Placeholders on this page**
>
> | Placeholder | Meaning |
> |---|---|
> | `<hub>` | SSH target of the instance's service user: `blackup@<host>` (production) or `blackup-test@<host>` (test instance) |
> | `<host>` | the hub machine |
> | `<admin>` | an account on the hub machine with passwordless `sudo`, only needed for `create-service-user.sh` |
> | `<client>` | SSH target of a client, or `local` for the machine you run the script on |
> | `<pool>` | a pool name |
>
> Every hub script also takes `--jump <jump-host>` for a hub that the machine you
> run it on reaches only through another SSH host. The examples leave it out.

**Where things run:** the hub scripts (`scripts/hub/*.sh`) run on your own
machine in a checkout of this repository and reach the hub over SSH.
`setup.sh` builds blackup from that checkout (`make build`, so Go must be
installed), so check out the release tag you want to run first, e.g.
`git checkout v0.8.1`. The `blackup` commands run where each step says: on a
client, or on the hub itself after `ssh <hub>`.

## 1. What the hub is

*Step by step: [Do I need a hub?](guide/need-a-hub.md)*

The hub is an **ordinary pool member** that is always running and reachable at
a fixed address. The code has no hub concept: it is a regular device (default
name `hub`) on which blackup runs as a systemd user service with linger. It
has its own local copy of every pool it is a member of and announces its
fixed address through the pool ledger (`blackup device addresses set …`);
discovery and relays stay active in addition.

The hub runs as an unprivileged service user (`blackup`, or `blackup-test`
for the test instance). Only `create-service-user.sh` needs admin rights, and
only once (section 2).

> **Residual risk "the hub holds plain text and the secret":** whoever takes
> over the hub machine has all files of the pools the hub is in, and can
> admit and remove devices there. Deliberately accepted. In an emergency,
> remove the hub on a member with `blackup pool remove <pool> hub`; that
> renews the secret.

<a id="produktiv-einrichten"></a>

### Setting up production

The order for the production instance. For a test instance use the user
`blackup-test` and add `--instance test` to every script.

1. **Clients:** install blackup on each client with `scripts/install.sh`
   (see [`gui.md`](gui.md#install-and-update)) and create or join the pool
   (`blackup pool create …`, `blackup pool join …`).
2. **Service user** (once, as an admin with passwordless `sudo`, section 2):
   `scripts/hub/create-service-user.sh <admin>@<host>`
3. **Instance** (as the service user, section 2):
   `scripts/hub/setup.sh <hub>`
4. **Pools to the hub** (per pool, on a member, section 3):
   `blackup pool invite <pool> | scripts/hub/join.sh <hub>`;
   wait until `blackup pool show <pool>` shows the hub as a member.
5. **Backup target** (in a real terminal, section 8.1):
   `scripts/hub/backup-setup.sh <hub> --storagebox uNNNNNN-subN --subdir <base-directory>`;
   put the passphrase into the password manager immediately.
6. **On the hub** (`ssh <hub>`): per pool `blackup backup enable <pool>`
   (paper key into the password manager), then set up, enable and test the
   notification channels (section 8.1, in detail [`backup.md`](backup.md)
   section 5).
7. **Restore from a client** (per client, section 8.2): on the client
   `blackup backup remote set <hub>` and confirm the hub's host key once
   (the client must reach the hub via `ssh`, if necessary through an alias in
   `~/.ssh/config`), then on your machine
   `scripts/hub/allow-restore.sh <hub> --client <client>`;
   test: `blackup pool versions <pool> .` on the client.
8. **Optional:** let the members change the hub's backup settings of their
   pools (section 8.6).

## 2. Setting up

*Step by step: [Set up a hub](guide/set-up-a-hub.md)*

On your machine in the repository:

```bash
# once, as an admin (passwordless sudo): service user, linger, ufw, SSH key
scripts/hub/create-service-user.sh <admin>@<host>                   # prod: user blackup, port 22000
scripts/hub/create-service-user.sh <admin>@<host> --instance test   # test: user blackup-test, port 22001

# afterwards everything as the service user, without sudo
scripts/hub/setup.sh blackup@<host>                                 # production instance (port 22000)
scripts/hub/setup.sh blackup-test@<host> --instance test            # test instance (port 22001)
scripts/hub/setup.sh <hub> --dry-run                                # only show what would happen
```

### Service user

`create-service-user.sh <admin>@<host> [--instance prod|test]` runs once as
an admin. It:

- creates the service user (`blackup` or `blackup-test`; `--user
  blackup-<suffix>` for a further instance, other names are refused) with a
  locked password, no `sudo` and not in the group `docker`. The new user gets
  UID = GID = the smallest ID from 2000 up that is used by neither an account
  nor a group nor a **running process** (container processes have UIDs that
  are not in `/etc/passwd`);
- enables linger, so the user's services run without a login;
- opens the instance port in ufw (only rules with the comment `blackup`);
- adds the public SSH key of the machine that opens the last SSH connection
  (with `--jump` the jump host, otherwise this machine) to the user's
  `authorized_keys`. It takes the first entry of the `IdentityFile` list from
  `ssh -G <service-user>@<host>` whose private key exists and whose public
  key is of type `ssh-ed25519` or `ssh-rsa`, read from the `.pub` next to it
  or, if that is missing, derived with `ssh-keygen -y` from the unencrypted
  key (so an `IdentityFile ~/.ssh/hub_key` from `ssh_config` works even
  without `hub_key.pub`; without an entry ssh yields its defaults
  `id_rsa`, `id_ecdsa`, `id_ecdsa_sk`, `id_ed25519`, `id_ed25519_sk`, and an
  ECDSA key is skipped), then `~/.ssh/id_ed25519` or `id_rsa`. `--key <file>`
  overrides the choice. The output names the chosen key; existing lines in
  `authorized_keys` stay, and a repeated run only adds;
- logs in from exactly that machine with
  `ssh -o BatchMode=yes <service-user>@<host> true` and prints a warning
  pointing to `--key` if that fails (no abort);
- finally checks that the user has no `sudo`.

**Security note:** the service user is the normal case: no `sudo`, not in
the group `docker`, password locked, its own home and its own
`systemd --user` manager. A flaw in Syncthing or blackup thereby stays in the
service user's home; other containers and services on the machine are not
reachable. Test and production each have their own user and share no files
or keys. `setup.sh` warns if the logged-in hub user is in one of the groups
`sudo`, `admin`, `wheel`, `docker`, `lxd`, `disk` or `root` (the same list
that `create-service-user.sh` rejects).

### Instance

`setup.sh <hub>` runs as the service user. More options: `--address <ip>`
(otherwise the IPv4 with which the hub goes to the internet; an IPv6 address
is put into `[…]` in the URLs automatically) and `--name <device-name>`
(a new hub without it is called `hub` or `hub-test`; an existing one keeps
its name).

The script builds blackup (linux/amd64) from your checkout, downloads
Syncthing v2.1.3 with a pinned SHA256 sum (cache `~/.cache/blackup-hub`),
copies both binaries to the hub (base64 encoded over the same SSH connection
as the other commands, so it works through a jump host) and sets only its own
keys in `config.json`; other settings stay. A file `managed-by` next to
`config.json` marks the instance: `blackup update` refuses there and names
`setup.sh` instead, and so does the notice about a new version. For the test instance
`listen_addresses`, `default_pool_dir` and `restore_dir` are set anew on
every run, so a test hub never touches `~/blackup` or `~/blackup-restore`
(`restore_dir` is not under the pool folder, so no pool can lie on top of
it). Then it installs the systemd user unit from
`packaging/systemd/blackup.service.in` (`TimeoutStopSec=120`: the daemon
needs up to ~50 s to stop, API 5 s, borg checkpoint after SIGINT up to 35 s,
then Syncthing 10 s), checks that linger is enabled (otherwise it aborts with
a pointer to `create-service-user.sh`; ufw and linger are not the business
of `setup.sh`), starts the service, announces the fixed address (`tcp://`
and `quic://`) and shows version, addresses and `status`. At the end it
checks from your machine via TCP whether the port is reachable.

| | prod | test |
|---|---|---|
| Binaries | `~/.local/bin` | `~/.blackup-test-home/bin` |
| Configuration | `~/.config/blackup/config.json` | `~/.blackup-test-home/config.json` |
| State | `~/.local/state/blackup` | `~/.blackup-test-home` |
| Unit | `blackup.service` | `blackup-test.service` (`BLACKUP_HOME=%h/.blackup-test-home`) |
| Port | 22000 | 22001 (`listen_addresses`, plus relay listener `dynamic+https://relays.syncthing.net/endpoint`) |
| Pools without `--path` | `~/blackup/<pool>` | `~/blackup-test/<pool>` (`default_pool_dir`) |
| Restores without `--to` | `~/blackup-restore` | `~/.blackup-test-home/restore` (`restore_dir`) |

Needed on the hub: Python 3 (to write `config.json`), `base64`, `systemd`.

**Provider firewall:** if the hosting provider filters traffic in front of
the machine, open the instance port there too (TCP and UDP). `setup.sh`
warns when the port is not reachable from outside, but it never changes a
provider firewall; ufw rules on the machine are managed solely by
`create-service-user.sh`.

## 3. Adding a pool to the hub

On a member of the pool:

```bash
blackup pool invite <pool> | scripts/hub/join.sh <hub>
blackup pool invite <pool> | scripts/hub/join.sh blackup-test@<host> --instance test
```

`join.sh` reads the invite code from standard input (when interactive it
asks for it) and runs `blackup pool join -` on the hub; the code is never on
a command line, neither locally nor on the hub. Afterwards it shows
`blackup pool list` (the script does not know the pool name). If the name
is already taken on the hub: `--local-name <name>`.

Alternatively by hand on the hub:

```bash
ssh <hub>
blackup pool join -          # paste the code, Enter
```

The pool lands in `<default_pool_dir>/<pool name>`, so by default
`~/blackup/<pool name>` (test instance: `~/blackup-test/<pool name>`).

> **Caution on development machines:** `~/blackup` is only the default. On a
> machine where `~/blackup` is already something else (often the checkout of
> this repository), set `default_pool_dir` in `config.json` to another
> absolute path before the first join without `--path`, or always give
> `--path`.

## 4. Removing a pool from the hub

*Step by step: [Look after the hub](guide/look-after-the-hub.md)*

- On another member: `blackup pool remove <pool> hub` removes the hub and
  renews the secret (it cannot get back in with the old code).
- On the hub itself: `blackup pool leave <pool>`; the files stay in the pool
  folder.

## 5. Updating blackup and Syncthing

*Step by step: [Look after the hub](guide/look-after-the-hub.md)*

**Updating blackup:**

1. In your checkout, check out the new release tag (`git fetch --tags &&
   git checkout vX.Y.Z`). `setup.sh` builds from the working tree, and the
   version the hub shows comes from `git describe`.
2. Run `scripts/hub/setup.sh <hub>` again with the same options as the first
   time (it sets the device name only with `--name`; a new hub without it is
   called `hub` or `hub-test`, an existing one keeps its name). It
   replaces the binaries and the unit and restarts the service;
   configuration and pool data stay. Changes to the unit template reach the
   hub only with this run.
3. Then update the clients one after another, with "Update now" in the window or
   `blackup update` there ([operation.md, section 2.1](operation.md#21-clients)).

Update the hub first: features that clients use through the hub need a hub
that has them. For example, an older hub answers a request to read or change
its backup settings (new in v0.4.0) with "the hub runs an older blackup
without this feature; update blackup on the hub". The full procedure for all
devices, including the upgrade from v0.3 to v0.4, is in
[`operation.md`](operation.md).

**v0.7.0 and v0.8.0 side by side** (earlier versions; syncing is not
affected):

| Hub | Client | What works |
|---|---|---|
| v0.7.0 | v0.8.0 | `pool versions` and `pool restore` as before, also from the hub; `--beside` with a version from the hub needs `--yes`, because its size is not known, and `--dry-run` cannot preview it. `pool browse` shows the folder as it is now with this device's versions only, no past states, and says to update the hub |
| v0.8.0 | v0.7.0 | `pool versions` and `pool restore` as before; `pool browse` and `--beside` come with updating the client |

**v0.8.0 and v0.8.1 side by side** ([ignored
files](guide/ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it)
in a folder that is deleted, renamed or moved on another device; each device
protects only its own, and only once it is updated itself):

| Hub | Client | What works |
|---|---|---|
| v0.8.0 | v0.8.1 | the client keeps its ignored files; the hub still deletes its own for good |
| v0.8.1 | v0.8.0 | the hub keeps its ignored files; the client still deletes its own for good |

**Syncthing upgrade:** deliberately a code change via PR:

1. Change `ST_VERSION` and `ST_SHA256` in `scripts/hub/lib.sh`. The sum is in
   the release's `sha256sum.txt.asc`, line
   `syncthing-linux-amd64-<version>.tar.gz`. **Verify the signature of this
   file first**, otherwise the sum is only as trustworthy as the download
   itself: download `sha256sum.txt.asc`, import Syncthing's release signing
   key (see <https://syncthing.net/security/>) and run
   `gpg --verify sha256sum.txt.asc`; adopt the sum only on "Good signature".
2. Update `SYNCTHING_VERSION` in `.github/workflows/ci.yml` (integration
   tests, only via `workflow_dispatch`) accordingly.
3. Integration tests green (locally `make integration`), then run
   `setup.sh` again.

## 6. Diagnostics

*Step by step: [Look after the hub](guide/look-after-the-hub.md)*

On the hub (`ssh <hub>`; test instance: `-u blackup-test` and
`export BLACKUP_HOME=~/.blackup-test-home`, binary under
`~/.blackup-test-home/bin`):

```bash
journalctl --user -u blackup -f           # service log
systemctl --user status blackup
blackup status                            # daemon, Syncthing, pools, device ID
blackup device addresses                  # announced fixed addresses
blackup pool show <pool>                  # members, sync state per member
blackup pool pending <pool> --device hub  # what the hub still lacks (on a member)
blackup stats                             # transfer statistics
```

As an admin, `sudo -u blackup -H ~blackup/.local/bin/blackup status`
works too, without an `XDG_RUNTIME_DIR=` prefix: without the variable the CLI
finds the daemon's socket in `/run/user/<uid>` (see
[`operation.md`, 3.3](operation.md#33-environment-variables)).

If the hub does not come up: `ss -tulpn | grep 2200`, `ufw status` (as an
admin), check the provider firewall. Without a reachable port the hub works
via relays anyway, only slower. General troubleshooting for the daemon and
for syncing is in [`operation.md`](operation.md).

### Pausing the hub

The hub can be paused like any device, but only on its own command line
(`ssh <hub>`, then `blackup pause [--for 1h]` and `blackup resume`); no client
can do it. What that means in general:
[`operation.md`, section 6](operation.md#6-pausing). For a hub:

- the clients see it as offline, and nothing is passed on through it;
- **no backups** are made until it resumes;
- versions, restores and alarms through the hub keep working;
- after 24 hours the alarm goes to the hub's channels, and clients that ask
  this hub show it too. Only resuming on the hub ends it;
- the same goes for the alarm when Syncthing is not back 10 minutes after a
  pause.

## 7. Teardown

*Step by step: [Look after the hub](guide/look-after-the-hub.md)*

```bash
scripts/hub/remove.sh <hub>                                     # service, unit, binaries
scripts/hub/remove.sh <hub> --purge                             # additionally the data (asks)
scripts/hub/remove.sh blackup-test@<host> --instance test       # test instance, always with data
scripts/hub/remove.sh <hub> --purge --dry-run                   # only show

# as an admin: remove ufw rules (only with the comment blackup), linger and the user itself
scripts/hub/create-service-user.sh <admin>@<host> --instance test --remove --purge
```

Without `--purge`, removing the user keeps its home (the path is printed).
As a protection against typos, only accounts that `create-service-user.sh`
created itself (marker, UID, home) are changed or deleted.

`--purge` (prod) does **not** blanket-delete `~/blackup`, but only:

- the pool folders this instance knows, determined **before** stopping the
  service via `blackup pool list --json` and additionally from
  `~/.local/state/blackup/state.json` (so it also works when the daemon is
  not running); every path is resolved with `realpath` (a symbolic link in
  the path does not lead out of `$HOME`) and checked once more on the hub
  right before deleting; only paths below the real `$HOME` are deleted,
  everything else is reported and stays; folders outside `default_pool_dir`
  (joined with `--path`) are marked in the list,
- `~/.config/blackup` and `~/.local/state/blackup`,
- `~/blackup` itself only if it is empty afterwards.

The paths are fixed to the default locations that `setup.sh` sets up
(`XDG_CONFIG_HOME`/`XDG_STATE_HOME` are deliberately ignored).
`remove.sh` does not change ufw rules: `create-service-user.sh --remove`
deletes them, and only those with the comment `blackup` (other rules stay
and are reported; also when the user is already gone). It waits up to 20 s
for all of the user's processes to end before calling `userdel`.

The list is shown before deleting and must be confirmed with `yes`. If
neither the daemon nor `state.json` can name the pools, the script aborts
without changing anything. `--instance test` always deletes exactly
`~/.blackup-test-home` and `~/blackup-test`. Linger stays unchanged with
`remove.sh`; `create-service-user.sh --remove` switches it off together with
the user.

## 8. Backup and restore

The hub backs up the pools it is a member of with borg to a Hetzner Storage
Box. Clients ask it over SSH for versions and fetch restores from it. This
section covers setting that up; how backups run, the alarms and the restore
recipes are in [`backup.md`](backup.md).

**Target:** a Storage Box sub-account, and in it the subfolder `blackup/`
(test instance: `blackup-test/`). Other data in the sub-account is not
touched. The hub gets its **own** key
(`~/.ssh/blackup_storagebox`); it is **appended** to the sub-account's
`authorized_keys`, and all other keys stay. Account names appear nowhere in
the repository; they come only as parameters.

### 8.1 Setting up on the hub

*Step by step: [Turn on backups](guide/turn-on-backups.md)*

Prerequisite: the instance is running (`setup.sh`, section 2). Then, on your
machine in the repository:

```bash
# production instance
scripts/hub/backup-setup.sh <hub> --storagebox uNNNNNN-subN --subdir <base-directory>
# test instance
scripts/hub/backup-setup.sh blackup-test@<host> --instance test \
  --storagebox uNNNNNN-subN --subdir <base-directory>
# only show what would happen (downloads borg and checks the sum, changes nothing)
scripts/hub/backup-setup.sh blackup-test@<host> --instance test \
  --storagebox u000000-sub0 --subdir example-backup --dry-run
```

**Run it in a real terminal:** `backup-setup.sh` asks interactively
(confirmation of the box's host keys, main account password). Through
non-interactive wrappers (e.g. a wrapper script, CI) it hangs or fails.

`--storagebox` is the sub-account (pattern `uNNNNNN-subN`), `--subdir` its
base directory in the main account (only letters, digits, `.`, `_`, `-`, not
starting with `.` or `-`). The script derives the main account (`uNNNNNN`);
both hosts are called `<name>.your-storagebox.de`, SSH on port 23. The
script needs no sudo and is repeatable (what already fits stays):

1. **borg 1.4.5** (standalone binary `borg-linux-glibc231-x86_64`) is
   downloaded on your machine (cache `~/.cache/blackup-hub`), checked against
   the pinned SHA256 sum (deleted and aborted on mismatch) and copied to the
   service user's `~/.local/bin/borg` (only if a different one is there).
   On the hub, `borg --version` must say exactly `borg 1.4.5`. Ubuntu's apt
   package is not used.
2. `borg_path` in the instance's `config.json` is set to this path (other
   keys stay); the service restarts only if the value changes. If this
   restart fails, the next run repeats it (marker `.borg-path-restart-pending`
   next to `config.json`).
3. The hub key `~/.ssh/blackup_storagebox` (ed25519, no passphrase, comment
   `<service-user>@<hostname of the hub>`) is created if it is missing.
4. **Host key:** the hub scans the sub-account host and the main account
   host; both must show the same keys. The script shows the fingerprints and
   asks: "Do these match the fingerprints Hetzner publishes? [y/N]". Compare
   with those published in Hetzner's documentation (Storage Box, SSH host
   keys). Only on `y` are exactly the keys shown added to the hub's
   `known_hosts` (for both names). Aborting the input (Ctrl-D) counts as
   "no". If exactly these keys are already in `known_hosts`, the question is
   skipped.
5. **Adding the key via the main account** (`install-ssh-key` does not exist
   on this box generation): the hub opens an SSH master connection to the
   main account. ssh asks **once for the main account password** (interactive,
   `ssh -t`); it goes only to ssh and is never stored or logged; a wrong
   password ends with "login to the main account … failed", without changing
   anything. Over this connection it first checks that the base directory
   `<subdir>` exists (otherwise abort: a typo in `--subdir` creates
   nothing), then reads `<subdir>/.ssh/authorized_keys` (if it is missing,
   it starts with an empty file; **on any other error it aborts without
   writing**), appends the hub key only if it is missing, uploads the file
   as `authorized_keys.blackup-new` and puts it in place with `mv` (never a
   half file), then sets `.ssh` to 700 and the file to 600. At the end the
   master connection is closed.
6. **Login test** as the sub-account with the hub key (`ls`, BatchMode). This
   test also runs before step 4: if the login already works (repetition,
   e.g. on a borg update), steps 4 and 5 are skipped entirely: no question,
   no main account password.
7. `blackup backup init --target
   ssh://<sub-account>@<sub-account>.your-storagebox.de:23/./blackup[-test]
   --ssh-key ~/.ssh/blackup_storagebox` (`remote_path` stays at the default
   `borg-1.4`). The **passphrase appears only here on the terminal**: put it
   into the password manager immediately. If the backup is already set up,
   `init` is skipped and the existing target is shown; if it differs from the
   computed one (wrong `--storagebox` or `--instance`?), the script warns.
   A different target is never silently adopted.

Afterwards, on the hub, add the pools one by one:

```bash
blackup backup enable <pool>          # creates the repository, shows the paper key once
blackup backup status
```

Then set up the notification channels (ntfy, mail, Uptime Kuma), switch each
one on and send a test: [`backup.md`](backup.md) section 5 has the commands.

**What belongs in the password manager:** the passphrase (once per hub, from
`backup init`) and the paper key of **each pool** (from `backup enable`).
If the hub is lost, nobody can read a backup without the passphrase; the
paper key is needed as well when the key inside the repository is damaged.

### 8.2 Authorizing clients for restores

*Step by step: [Connect a device to the hub](guide/connect-to-hub.md)*

On the client, first set the hub; this creates the restore key
(`~/.ssh/blackup_restore`, with `BLACKUP_HOME` below it
`remote/id_ed25519`):

```bash
blackup backup remote set <hub>
```

Then on your machine in the repository, per client:

```bash
scripts/hub/allow-restore.sh <hub> --client <client>                       # client via ssh
scripts/hub/allow-restore.sh <hub> --client local                          # this machine
scripts/hub/allow-restore.sh blackup-test@<host> --instance test --client <client>
scripts/hub/allow-restore.sh <hub> --client <client> --dry-run
```

The script asks the client (`blackup backup remote show --json`; `--instance`
applies there too: test = `~/.blackup-test-home`) for the device ID and
public key, checks both strictly (Syncthing device ID, `ssh-ed25519` key; a
comment with unusual characters is omitted) and enters on the hub in
`~/.ssh/authorized_keys`:

```
command="env XDG_RUNTIME_DIR=/run/user/<uid> [BLACKUP_HOME=…] <binary> remote-serve --device <id>",restrict ssh-ed25519 …
```

(`allow-restore.sh` keeps the `XDG_RUNTIME_DIR` prefix; it is harmless, the
CLI would find the socket without it.)

With this key only `remote-serve` works on the hub (no shell, no
forwarding), and only for pools of which the device is a member according
to the ledger. What a device may ask with it:

| Operation | What it gives |
|---|---|
| `versions` | the earlier versions of one path |
| `catalogue` | the merged list of all backups of a pool and the versions the hub keeps ([`backup.md`](backup.md#browsing-and-restoring-without-the-hub)) |
| `export` | the files of one version, as a tar stream |
| `alarms`, `alarm-history`, `ack` | the alarms this device may see, and marking them as read |
| `info` | the hub's blackup version |
| `backup-info`, `backup-set` | the backup state and settings (section 8.6) |

At most 3 version lists, catalogues or exports run on the hub at the
same time (across all clients); more are rejected immediately with "the hub
is busy … try again in a minute" (querying alarms is not limited). An
export waiting for the borg slot (e.g. behind a running backup) does not
occupy one of these places. An old line of the same device is replaced,
other lines stay.

The client must already have the hub's host key in `~/.ssh/known_hosts`
(blackup never asks, otherwise "hub not reachable"); once by hand:
`ssh -i ~/.ssh/blackup_restore -o IdentitiesOnly=yes -T <hub>`, confirm the
fingerprint (the error message afterwards is normal; see
[`backup.md`](backup.md) section 6). Test on the client:
`blackup pool versions <pool> <path>`.

A client that your machine cannot reach directly via ssh needs an ssh alias
(e.g. with `ProxyJump`). Without ssh access (e.g. a container), take the line
from `blackup backup remote show` on the client and enter it on the hub by
hand, replacing `blackup` as above with
`env XDG_RUNTIME_DIR=… [BLACKUP_HOME=…] <binary>` of the instance.

### 8.3 Where things are

| | Location |
|---|---|
| borg | service user's `~/.local/bin/borg` (`borg_path` in `config.json`) |
| hub key for the Storage Box | `~/.ssh/blackup_storagebox` (+ `.pub`) |
| backup settings, passphrase, status, index, catalogue | prod `~/.local/state/blackup/backup/`, test `~/.blackup-test-home/backup/` |
| remote-settings switch and limits | `backup/remote-settings.json` in that folder (section 8.6) |
| notifications, alarm log | prod `~/.local/state/blackup/notify/`, test `~/.blackup-test-home/notify/` |
| repositories | Storage Box, `<subdir>/blackup/<pool-id>` or `<subdir>/blackup-test/<pool-id>` |
| client authorizations | service user's `~/.ssh/authorized_keys` (lines with `remote-serve`) |

### 8.4 Withdrawing access

*Step by step: [Look after the hub](guide/look-after-the-hub.md)*

- **Locking out a client:** `scripts/hub/allow-restore.sh <hub> --client
  <client> --remove` (removes only that device's line). If the client is no
  longer reachable: on the hub, delete the line with `--device <device-id>`
  from `~/.ssh/authorized_keys`. Whoever is removed from the pool loses
  access anyway. A locked-out client keeps its copy of the list, including the
  names of deleted files, and can still browse it; the copy goes when its hub
  setting changes or the device leaves the pool.
- **Withdrawing the hub key on the box:** via the main account
  (`sftp -P 23 uNNNNNN@uNNNNNN.your-storagebox.de`, main account password)
  download `<subdir>/.ssh/authorized_keys`, delete the line with the comment
  `blackup@<hostname>` or `blackup-test@<hostname>` and upload the file
  again. The other lines stay unchanged.

### 8.5 borg update

Deliberately via PR, like Syncthing: change `BORG_VERSION`, `BORG_NAME` and
`BORG_SHA256` in `scripts/hub/lib.sh`. Adopt the sum only after the GPG
signature of the release binary has been verified (`<binary>.asc` from the
GitHub release, key of Thomas Waldmann
`6D5B EF9A DD20 7580 5747 B70F 9F88 FB52 FAF7 B393`, `gpg --verify`; only on
"Good signature"). Then run `backup-setup.sh` again; it copies the new
binary (the service does not need to restart for that). Because the hub key
then already works, it asks neither for the host key nor for the main
account password. `remote_path` on the box (`borg-1.4`) fits all 1.4.x.

### 8.6 Letting members change backup settings

*Step by step: [When backups run and how long they stay](guide/backup-schedule.md)*

By default only the hub changes its own backup settings. The admin can allow
the members of a pool to change that pool's backup settings (timing,
retention, shrink guard) from their own devices, within limits, in the GUI
("Hub & backup") or with `blackup backup set <pool> --via-hub …`. The switch is
**off** (`deny`) by default and exists only in an SSH shell on the hub; no
client and no `remote-serve` operation can reach it.

```bash
blackup backup remote-settings status       # on the hub: switch and limits
blackup backup remote-settings allow        # on, with the default limits
blackup backup remote-settings allow --min-keep-daily 14 --max-quiet 30m   # on, with your own limits
blackup backup remote-settings deny         # off (the default)
```

`allow` stores the limits in `backup/remote-settings.json` (running it again
replaces them) and refuses a `--max-quiet` below 60 s or a
`--max-max-interval` below 1 h, the fixed floors for members; `deny` takes
effect with the next request. Every accepted
change is announced through the hub's notification channels. The limits and
their defaults, the rules every change must pass, what members see, turning
it off again and the error messages are in [`backup.md`](backup.md)
section 4.1.

## 9. Limits

*Step by step: [Limits](guide/limits.md)*

- **Full disk:** Syncthing stops (`minDiskFree`) without deleting;
  `blackup notify` reports low space (`disk_min_free`, default 10 %).
- **Syncthing version pinned (v2.1.3), borg pinned (1.4.5):** no auto-update,
  security updates only via PR (sections 5 and 8.5).
- **A provider firewall** is only detected (warning), not changed.
- **`create-service-user.sh` needs admin rights once** and touches only its
  own accounts: `--user` must be named `blackup` or `blackup-<suffix>`, an
  existing account only with the marker `blackup service user` in the GECOS
  field, UID ≥ 1000 and home `/home/<name>` (otherwise abort, regardless of
  groups). An account in `sudo`, `admin`, `wheel`, `docker`, `lxd`, `disk`
  or `root` is rejected and never silently changed. The password is locked
  and checked on every run, linger confirmed via
  `/var/lib/systemd/linger/<name>`. It sets up `~/.ssh` and
  `authorized_keys` **as the service user** (`sudo -u <name> -H`), never as
  root, because root would follow a symlink placed there (e.g. to
  `/etc/passwd`). If `~/.ssh` or `authorized_keys` is a symlink, it aborts.
  A home kept after `--remove` without `--purge` is adopted when the user is
  created again (`chown -R`).
- **UID collision with containers** (`useradd` can give the
  service user a UID, such as 1001, under which containers on the same machine
  already run; both could then access each other's files and processes): new service users
  therefore get an ID from 2000 up that no running process uses either (see
  section 2). If, on a repeated call, a process with the UID or GID of an
  existing service user runs outside its own session (cgroup not under
  `user-<uid>.slice`, e.g. `docker-…scope`), the script aborts with "UID/GID
  collision": remove the user with `--remove` and create it again. If the
  named process is not a container but e.g. a cron job of the service user or
  a leftover `sudo -u` in an admin session, end that process instead (the
  message says so too). `--remove` waits only for the user's own
  processes, names foreign ones with the same ID and leaves them running (it
  never ends processes). IDs that exist only in files of stopped containers
  are not detected.
- **Fixed address outdated:** discovery and relays still work, only the
  direct connection fails until `setup.sh` (or `blackup device addresses set
  …`) corrects the address.
- **Residual window on purge (TOCTOU):** between the `realpath` check on the
  hub and the `rm -rf` a tiny time window remains in which a process of the
  same user could swap a path component for a symlink; accepted (only the
  own user can do that, and the service is already stopped).
- **ufw rules belong to blackup only by comment:** `create-service-user.sh`
  creates a rule only if none exists for the port/protocol, and `--remove`
  deletes only rules with the comment `blackup`; whoever creates a rule by
  hand with this comment loses it on teardown.
- **Trade-off of remote backup settings:** even with the lower limits, a
  member can lower retention down to the limit once the admin has set
  `allow` (section 8.6). The default `deny` and the notice on every change
  counter this; the limits should be chosen so that the lowest allowed
  values are still acceptable.
- Automated tests (run with `make test`): the helper functions in
  `scripts/hub/lib.sh` (UID choice, process classification, key choice:
  `scripts/hub/lib_test.sh`) and the flow of `create-service-user.sh`
  against fakes for ssh, sudo, useradd & co. and a fake `/proc`
  (`scripts/hub/create-service-user_test.sh`); the other scripts: acceptance
  by `shellcheck` (`make lint`), `--dry-run` and E2E.
