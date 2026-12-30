# Backup, notifications, versions

*Deutsch: [backup.de.md](backup.de.md)*

This page is for the hub operator (sections 1 to 5 and 7) and for everyone
who wants files back (section 6). Setting up the hub and its backup target is
described in [`hub.md`](hub.md) (section 8), the structure of the code in
[`architecture.md`](architecture.md#10-backup-notifications-versions).

In short: the hub backs up the pools it is a member of with **borg 1.4.5**,
encrypted and deduplicated, to a **Hetzner Storage Box** (one repository per
pool). If something goes wrong, it reports via **ntfy**, **mail** and/or
**Uptime Kuma**. Earlier states of files and folders are looked at with
`blackup pool browse` and `blackup pool versions` and brought back with
`blackup pool restore`, on the hub and on every client that may ask the hub.

All addresses on this page are placeholders (`example.org`,
`u000000-sub0`); real credentials never belong in the repo. `<hub>` is the
SSH target of the hub's service user, `blackup@<host>` with `<host>` the hub
machine (see [`hub.md`](hub.md) for all placeholders).

## 1. What is backed up

- The **data folder** of every pool for which `blackup backup enable <pool>`
  was run (by default none). An archive is named `<pool-name>-<UTC time>`,
  e.g. `Projects-2026-10-09T16:02:11Z`; characters other than
  `A–Z a–z 0–9 . _ -` in the pool name become `_`.
- **Not** backed up: Syncthing's own files in the pool root folder
  (`.stfolder`, `.stversions`, `.stignore`; blackup rewrites `.stignore`
  from the ledger) and temp files (`.syncthing.*.tmp`, `~syncthing~*.tmp`)
  in all folders. A `.stignore` in a subfolder is a normal file and is
  backed up.
- **Not** backed up: control folder and ledger (they contain the pool
  secret; a pool can be set up again with a new invitation).
- Whatever the pool's exclude list excludes never reaches the hub in the
  first place and is therefore not in the backup either.
- The target is `<target>/<pool-id>`, e.g.
  `ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/<pool-id>`.
  A repository is borg's storage for all archives of one pool. Encryption
  is `repokey-blake2`; the key lives in the repository, protected by a
  passphrase (one per hub).

## 2. Setting up on the hub

*Step by step: [Turn on backups](guide/turn-on-backups.md)*

Prerequisite: the hub instance is running (`scripts/hub/setup.sh`, see
[`hub.md`](hub.md) section 2). Then, on your machine in a checkout of the
repository:

```bash
scripts/hub/backup-setup.sh <hub> --storagebox uNNNNNN-subN --subdir <base-directory>
# test instance: blackup-test@<host> … --instance test
# only show: … --dry-run
```

The script downloads borg 1.4.5 (standalone binary, SHA256 pinned in the
script), creates the hub key `~/.ssh/blackup_storagebox`, has you confirm
the box's host keys, adds the key to the sub-account's `authorized_keys`
through the main account (asking for the **main account password once**)
and finally calls `blackup backup init`. All steps in detail:
[`hub.md`](hub.md) section 8.1.

**Run it in a real terminal:** because of these prompts (host key
confirmation, main account password), do not start it through
non-interactive wrappers (e.g. a wrapper script, CI).

**Passphrase:** `backup init` shows it **exactly once** on the terminal.
Put it into the password manager immediately. On the hub it lives in
`<state>/backup/passphrase` (0600).

Afterwards, add the pools one by one on the hub:

```bash
blackup backup enable Projects     # creates the repository, shows the paper key once
blackup backup status
```

**Paper key** (the repository's key as typeable text): `backup enable`
prints `borg key export --paper` of the new repository once, but only if it
creates the repository; for an existing one it shows instead how to get it
again (`eval "$(blackup backup env <pool>)" && borg key export --paper`).
Put it into the password manager as well (one per pool). It is only needed
if the key inside the repository itself is damaged (section 7).

`backup disable <pool>` stops backing up, the repository stays. blackup
never deletes a repository.

A local target (`blackup backup init --target /abs/folder`) works too, e.g.
for tests or a USB disk; then without `--ssh-key`.

## 3. When a backup is made

*Step by step: [When backups run and how long they stay](guide/backup-schedule.md)*

The daemon checks every enabled pool every minute. A backup is made when
**all** conditions are met:

1. Something has changed since the last successful run (a daemon restart or
   a gap in the history counts as a change too).
2. The last change is at least the **quiet time** (`quiet`) ago.
3. The pool is **complete** on the hub (Syncthing folder `idle`, nothing
   pending).

If there are changes, the hub backs up after `max_interval` since the last
success at the latest anyway; if the pool is not complete by then,
`partial_sync` appears in the status ("the last archive was taken while the
pool was still syncing"). Without changes nothing runs.

While the device that backs up is [paused](operation.md#6-pausing), no new run
starts: a running one finishes, `backup run` is refused, and `backup status`
says "syncing is paused". `enable`, `reindex` and restores still work. Due
backups follow after resuming, and `alarm_after` counts anew from then. Until
Syncthing is back after the pause, `backup run` stays refused.

A run is `borg create` (new archive) → `borg prune` (deletes old archives
according to the retention rules) → at most every 7 days `borg compact`
(frees the space of deleted archives); deadlines 6 h / 1 h / 1 h. Only one
borg runs per device at a time; restores wait for it. When the daemon shuts
down, a running borg gets the signal to abort (SIGINT) and may stop
cleanly; the interrupted run does not count as an error.

Settings (without a pool: global; with a pool: a deviation for that pool;
`--reset` discards a pool's deviations):

| Flag | Default | Meaning |
|---|---|---|
| `--quiet` | `1m` | quiet time after the last change (`0` = immediately) |
| `--max-interval` | `6h` | back up at least this often when something has changed |
| `--keep-within` | `2d` | keep all archives of this period |
| `--keep-daily` / `--keep-weekly` / `--keep-monthly` | `7` / `4` / `12` | one archive per day/week/month |
| `--shrink-guard` | `50` | shrink guard in percent (`0` = off) |

```bash
blackup backup set --keep-daily 14              # global
blackup backup set Projects --quiet 5m          # this pool only
blackup backup set Projects --reset             # back to the global values
```

**Back up now:** `blackup backup run <pool>` waits and shows the result;
`--no-wait` only queues the run. A `run` also clears a `CONFIG ERROR` or
`FAILING` state (new attempt immediately; the alarm stays until the result
is known, so there is no false "Resolved" in the middle of a run). If the
run ends with `FAILING`, `CONFIG ERROR` or `SUSPICIOUS`, the exit code is 1
(after the status line), so scripts notice.

**Protection rules:**

- **Empty guard:** if the pool folder is empty although the last archive had
  files, the hub does not back up, the pool becomes `SUSPICIOUS` and there
  is an alarm. It checks again hourly. If emptying it was intentional:
  `blackup backup run <pool> --accept-shrink`. If the folder is missing
  entirely, `--accept-shrink` does not help; then something is wrong with
  the folder.
- **Shrink guard:** if a new archive has fewer than `shrink_guard` % of the
  previous archive's files, the archive stays, but `prune` is suspended (old
  states stay), the pool is `SUSPICIOUS`, and there is an alarm. This stays
  so (also across further runs and errors) until you confirm with
  `backup run <pool> --accept-shrink`.
- **Errors:** an error leads to `FAILING` with retries (backoff = wait until
  the next attempt) after 5 min, 15 min, 1 h, then hourly, even without a new
  change. Only when the pool has been `FAILING` for longer than
  `alarm_after` (default 6 h) is there an alarm.
- **Configuration errors** (repository missing, wrong passphrase, SSH key
  rejected, unknown host key, invalid settings) → `CONFIG ERROR`, an alarm
  at once, no automatic retry until the settings change or `backup run`
  comes.
- **Lock after a crash:** during a run, borg sets a lock in the repository.
  If the last own run did not end cleanly (crash, power failure, or aborted
  at shutdown; borg may have been killed hard after 30 s), blackup breaks the
  orphaned lock itself before the next run (`break-lock`), and only then.
- **Broken status file:** if `<state>/backup/status/<pool-id>.json` is
  unreadable, the hub no longer backs up that pool but reports the alarm
  `backup:<pool-id>:status` at once; `backup status` shows the pool as
  `CONFIG ERROR` with the reason. The other pools keep running and alarming
  normally. Remedy: repair or remove the file (the pool then starts with a
  fresh status, the repository stays).
- **Pool left:** if the hub is no longer a member, the backup pauses
  (`DISABLED`); the repository stays.

## 4. Status and log

*Step by step: [States and messages](guide/states-and-messages.md)*

```bash
blackup backup status [<pool>]
```

```
POOL      STATE    LAST SUCCESS  NEXT       ARCHIVES  SIZE (dedup)
Projects  OK       today 14:02   on change  38        1.2 GB
Photos    FAILING  2 days ago    in 12 min  12        80 MB
                   since 2026-10-11 03:10: ssh: connect to host … timed out
```

(Example.) States:

| State | Meaning |
|---|---|
| `OK` | last run succeeded (with a warning: hint line `warning: …`) |
| `PENDING` | changes present, waiting for quiet time or completeness |
| `RUNNING` | borg is running right now |
| `FAILING` | error, the next attempt is under `NEXT` |
| `CONFIG ERROR` | setting/access broken, waiting for a fix or `backup run` |
| `SUSPICIOUS` | the empty or shrink guard tripped |
| `DISABLED` | switched off or the pool is no longer a member |

More tools:

```bash
blackup backup log Projects                 # last runs (start, result, archive, files, new, deleted)
blackup backup log Projects --failed --since 7d
blackup backup reindex Projects             # rebuild the archive index from the repository
journalctl --user -u blackup -f             # service log (every borg run, every delivery)
```

`backup log` reads `<state>/backup/runs/<pool-id>.jsonl` (last 2000 runs).
The archive index (the file list per archive, local on the hub) is the basis
of the **catalogue**, one merged list per pool from which `pool browse` and
`pool versions` answer (see
[`architecture.md`](architecture.md#the-catalogue)). `backup reindex`
rebuilds the index from the repository; this is needed after losing the
state folder, or when a backup has no file list: `pool versions` then reports
"not in the local index (run blackup backup reindex)", and `pool browse` says
that the list is incomplete.

Alarms also appear under `blackup status` (section "Alarms").

Status, `backup log`, alarms and notifications show a one-line summary of a
borg error (for a crash of borg itself, the final line of its Python
traceback). borg's whole output of the failed run is in the service log
(`borg_output`).

### 4.1 Changing hub backup settings from a client

*Step by step: [When backups run and how long they stay](guide/backup-schedule.md)*

By default only the hub itself can change its backup settings. The hub
admin can let the members of a pool change that pool's backup settings from
their own devices, within limits. The switch exists only locally on the hub
(in an SSH shell there) and is **off** by default (`deny`).

On the hub:

```bash
blackup backup remote-settings allow [--min-keep-within 1d] [--min-keep-daily 7] \
  [--min-keep-weekly 4] [--min-keep-monthly 0] [--min-shrink-guard <pct>] \
  [--max-quiet 1h] [--max-max-interval 1d]
blackup backup remote-settings deny
blackup backup remote-settings status
```

The limits are stored with `allow`; running `allow` again replaces them.

| Flag | Default | Meaning |
|---|---|---|
| `--min-keep-within` | `1d` | members cannot keep all archives for less than this |
| `--min-keep-daily` | `7` | members cannot keep fewer daily archives |
| `--min-keep-weekly` | `4` | members cannot keep fewer weekly archives |
| `--min-keep-monthly` | `0` | members cannot keep fewer monthly archives |
| `--min-shrink-guard` | the global default shrink guard at `allow` time (at least 1) | members cannot set the shrink guard below this percent; it can never be switched off |
| `--max-quiet` | `1h` | members cannot wait longer than this after a change |
| `--max-max-interval` | `1d` | members cannot set a longer max interval |

`allow` refuses a `--max-quiet` below `60s` and a `--max-max-interval`
below `1h`: members can never go below these fixed floors (rule 3), so a
lower maximum would leave them no value to set. Limits stored by an older
blackup that are below the floors still load and stay in force until the
next `allow`.

**Guard rules** for every change a client sends:

1. Only pools the requesting device is currently a member of according to
   the hub's ledger. Global defaults stay hub-only. On the hub the pool is
   named by its exact ID; the client daemon also accepts a pool name or an
   ID prefix (at least 4 characters) and resolves it before asking the hub.
2. Only the timing, retention and shrink guard fields (the same as
   `backup set`). `enable`, `disable`, `init` and `reindex` remain
   hub-only.
3. No value below its lower limit, and the shrink guard cannot be switched
   off (0 counts as below the limit). Timing has upper limits, so a member
   cannot postpone backups indefinitely: `quiet` at most `--max-quiet`,
   `max_interval` at most `--max-max-interval`. Fixed lower limits on top
   stop a member from making the hub back up continuously: `quiet` at least
   60 s, `max_interval` at least 1 h. Every time value is at most 10 years
   and every keep count at most 10000 (this also holds for `backup set` and
   the hub's limits). Only the fields the request changes are checked
   against the limits: a field equal to its current effective value is
   dropped first. So a value the hub admin set outside the limits neither
   blocks a member's unrelated change nor fails a request that only
   repeats it (such a request succeeds and changes nothing). A violation
   rejects the whole request; nothing is applied partially.
4. Every accepted change triggers a notice via the hub's configured
   channels (title "Backup settings of Projects changed", text "laptop
   changed the backup settings of Projects: keep_daily 14 → 7") and is
   recorded in the backup log (result `settings`) and the hub log with
   device, old and new values. The notice is a one-off hint: if the hub
   restarts before it is delivered, it is lost, but both logs keep the
   change (each channel queues at most 500 undelivered messages; beyond that
   the oldest hints are dropped, alarms never). A value equal to the current
   effective one is not a change: it is not stored as a pool override, so
   the pool keeps following the hub's defaults. At most 6 changes per device
   and pool are accepted per hour; more are refused ("try again later")
   until the hour has passed.
5. The hub never reveals the backup target (Storage Box host and user) to
   members.

On a client that has a hub set up (`blackup backup remote set`, section 6):

```bash
blackup backup status --via-hub                    # the hub's backups of this device's pools, their settings, and whether they can be changed from here
blackup backup set Projects --via-hub --keep-daily 14
```

`--via-hub` needs a pool for `backup set`, and `--reset` is only available
on the hub. The GUI ("Hub & backup", "Backup settings") does the same, and
shows the allowed minimum or maximum next to each field (see
[`gui.md`](gui.md)). Reading the hub's backup state through `--via-hub`
works even with `deny`; only changing settings needs `allow`.

**Turning it off:** `blackup backup remote-settings deny` on the hub takes
effect with the next request. Values members already changed stay as they
are; check them with `blackup backup status` and reset them with
`blackup backup set <pool> …` on the hub. A broken `remote-settings.json`
counts as `deny` for members (the hub logs a warning) until it is fixed;
`blackup backup remote-settings status` on the hub then reports the error,
and `allow` or `deny` replaces the file.

Errors:

- **"only changeable on the hub":** the hub has the switch on `deny`
  (error code `remote_settings_denied`). Text: "the backup settings can
  only be changed on the hub (there: blackup backup remote-settings
  allow)". The GUI shows the same hint.
- **"hub too old":** the hub runs an older blackup without this feature
  (error code `hub_unsupported`): "the hub runs an older blackup without this
  feature; update blackup on the hub". Update the hub with
  `scripts/hub/setup.sh` ([`hub.md`](hub.md) section 5).
- **"hub not reachable":** the client could not reach the hub over SSH,
  the hub did not answer within 60 s, or its answer was unreadable ("the
  hub answered nonsense: …") (error code `hub_unreachable`). The GUI says
  "The hub cannot be reached"; try again once the hub is back.

## 5. Notifications

*Step by step: [Get told when something is wrong](guide/alerts.md)*

Normally only the hub reports (channels are set up only there). Each
channel is independent: its own credentials, its own on/off switch; ntfy
and mail each have their own selection of event kinds
(`--events alarm,recovery,hint`, default all), Kuma gets only up/down. If
one channel fails, the others and the backup keep running undisturbed.
`notify set` only configures a channel; it is switched on with
`blackup notify enable <channel>` and off with
`blackup notify disable <channel>` (the settings stay).

Secrets (topic, token, password, push URL) are always passed as a **file**
on the hub that only the owner may read (`chmod 600`, otherwise blackup
refuses it). blackup remembers only the path, so the file has to stay where
it is. For example:

```bash
mkdir -m 700 -p ~/.blackup-secrets
( umask 077; cat > ~/.blackup-secrets/smtp-password )   # paste, Enter, Ctrl-D
```

### ntfy (phone push)

```bash
blackup notify set ntfy --generate-topic
blackup notify enable ntfy
```

`--generate-topic` creates a random topic (ntfy's name for the channel)
(`blackup-` + 24 characters) and shows it **once**. In the ntfy app,
subscribe to this topic on the server `https://ntfy.sh`. The topic is the
secret: whoever knows it reads along. To use your own topic instead of a
random one: `--topic-file <file>`; other server: `--url` (only `https://`;
`http://` only to `localhost`/`127.0.0.1`/`::1`, so topic and token never
travel unencrypted over the network; an older `notify.json` with another
`http://` URL no longer loads: alarm `notify:config-file`, then
`notify set ntfy --url https://…`); protected server:
`--token-file <file>`.

ntfy deliberately gets only the **title and time** (e.g. "Backup of
Projects is failing", "2026-10-10 03:10 UTC"), never file names, paths or
error texts. Details are in the mail and in `blackup notify status`.
Alarms arrive with high priority.

### Mail

A dedicated sender mailbox on your own mail server, login only over TLS:

```bash
blackup notify set mail --host smtp.example.org --port 587 --tls starttls \
  --user blackup@example.org --password-file ~/.blackup-secrets/smtp-password \
  --from blackup@example.org --to alerts@example.org
blackup notify enable mail
```

`--tls tls` for port 465; `--to` may be given several times.

### Uptime Kuma

In Kuma, create a monitor of type **Push** and set its **interval to 30
minutes**. The push URL (`https://kuma.example.org/api/push/TOKEN`)
contains the token, so pass it as a file (as with ntfy only `https://`,
`http://` only to your own machine):

```bash
( umask 077; cat > ~/.blackup-secrets/kuma-push-url )
blackup notify set kuma --push-url-file ~/.blackup-secrets/kuma-push-url
blackup notify enable kuma
```

The hub reports its overall state to Kuma every 10 minutes (`--interval`)
and additionally at once when it changes: `up` as long as no alarm is
unresolved, otherwise `down` with the **title** of the oldest unresolved
alarm ("… (+N more)"). Acknowledging changes nothing about that. That way
Kuma also shows "hub dead/offline" (no push any more) without false alarms.

### Testing, status, alarms

```bash
blackup notify test              # to all enabled channels; result per channel
blackup notify test mail
blackup notify status            # channels (last success/error, queued messages) and unresolved alarms
blackup notify history --since 30d
blackup notify ack <id>          # mark as read
blackup notify ack --all
```

What triggers an alarm:

| Alarm | Key |
|---|---|
| backup of a pool `FAILING` for longer than `alarm_after` | `backup:<pool-id>:failing` |
| backup `CONFIG ERROR` | `backup:<pool-id>:config` |
| a pool's status file unreadable (pool is not backed up) | `backup:<pool-id>:status` |
| empty or shrink guard | `backup:<pool-id>:suspicious` |
| low space (below `disk_min_free`) on the pool or state folder | `disk:<mount point>` |
| `backup.json`/`notify.json` unreadable, alarm log broken | `backup:config-file`, `notify:config-file`, `notify:alarm-log` |
| syncing [paused](operation.md#6-pausing) for over 24 hours | `pause:device` |
| Syncthing not back 10 minutes after a [pause](operation.md#64-if-syncthing-does-not-start-again) | `pause:syncthing` |

The backup alarms are re-evaluated after every run and additionally every
minute, also while a long run of another pool is in progress. The disk
alarm is called `Low disk space on <device>`; which folder is affected is
only in the text (mail, `notify status`), not in the title (ntfy).

The alarm for a failing backup names when the failures began (the first
failed run): the GUI and `notify status` show that start in the local time
of the device you look at ("Problem since …" in the GUI, "since 2026-10-14
17:01: …" in `notify status`), the mail in UTC ("since 2026-10-14 15:01
UTC: …"). ntfy shows only the title and the time of the alarm. The
"device not seen for a long time" hint (below) names when the device was
last seen the same way (GUI: "Last seen …"; its text gives the age, e.g.
"last seen 15 days ago").

Every new alarm is reported **exactly once**; when the cause is gone, an
all-clear follows ("Resolved: …"). If it occurs again later, that is a new
alarm. Acknowledged alarms stay visible as long as they are unresolved.
Reminders for unacknowledged alarms are off; switch them on with
`blackup notify set --remind 1d` (off: `--remind off`). The disk alarm only
disappears once 2 percentage points more are free than the threshold (no
flapping).

General settings: `blackup notify set --alarm-after 6h
--disk-min-free 10%`.

**"Device not seen for a long time"** is a hint, not an alarm (it never goes
to Kuma), per device and off by default:

```bash
blackup notify stale laptop 3d
blackup notify stale laptop off
```

A message that a channel does not accept is retried after 1 min, 5 min, 15
min, then hourly, and given up after 24 h (visible in `notify status`).
What was not yet delivered at shutdown is sent by the daemon after the
restart (if younger than 24 h); a restart never reports anything twice.

On a **client** with a hub set up (section 6, "Recipe: from the laptop via
the hub"), `notify status`/`history` also show the hub's alarms (marked
`[hub]`), and `notify ack` acknowledges them there. The client sees only
alarms of its own pools and the hub's general ones (settings files, alarm
log, space on the state folder).

## 6. Versions and restore

*Step by step: [Where versions come from](guide/where-versions-come-from.md),
[Find a deleted file](guide/deleted-file.md), [Get an older version of a file](guide/older-version.md),
[On the command line](guide/versions-command-line.md)*

The window offers this in the tab "Earlier versions" of a pool, see
[gui.md](gui.md#earlier-versions). There are four sources of earlier states:

| Source | ID | Where |
|---|---|---|
| own Syncthing versions (`.stversions`, default 7 days) | `local:<path>` | every device |
| the hub's Syncthing versions | `hub:<path>` | client via the hub |
| borg archives | `backup:<archive name>` | hub; client via the hub |
| current state | `current` | everywhere |

```bash
blackup pool versions <pool> <path>
```

- **File:** all versions, newest first, with ID, modification time, size,
  source. If a file stays the same across many archives, that is **one** row
  (e.g. "in 38 backups, 2026-09-30 16:02 … 2026-10-09 16:02").
- **Folder:** the points in time at which a state exists (each archive whose
  contents are known, plus `current`), with number of files and size.
- `<path>` is relative to the pool folder or absolute inside it; `.` is the
  whole pool. It does not have to exist any more; deleted files and folders
  are the main case. blackup also finds umlauts in the respective other
  Unicode form (NFC/NFD, Latin letters only).

### Looking through earlier states

```bash
blackup pool browse <pool> [folder] [--at <time>] [--search <text>]
```

`pool browse` lists a folder of the pool without you knowing any path
beforehand, deleted files and folders included. Without `--at` it shows the
folder as it is on this device now; with `--at` as it was in the newest
backup at or before that time, whose ID it prints for
`pool restore --version`:

```
$ blackup pool browse Projects notes --at "2026-12-20 12:00"
State of 2026-12-20 11:05 (backup:Projects-2026-12-20T10:05:00Z)
NAME        CHANGED           SIZE      NOTE
archive/    -                 12 files
budget.ods  2026-12-18 09:30  48.2 kB   Deleted before 2026-12-19 08:00
plan.md     2026-12-20 09:30  2.1 kB
```

(Example.)

- Times are local. A time typed to the minute (`2026-12-20 11:05`,
  `yesterday 18:00`) means the whole minute, so the time that is shown picks
  the state it belongs to.
- `--search <text>` finds the text in names or paths, in all folders below
  `[folder]`, ignoring case and Unicode form; with `--at` it searches that
  state. It shows at most 200 hits and says if there are more.
- Without `--at`, ignored files are not listed; with `--at`, everything the
  backup has is. A file that the ignore list excepts (`!/a/b` before `/a`) is
  listed together with the ignored folder it is in; an ignored folder with too
  much in it to find that out is listed in any case. Syncthing's own files are
  never listed; symbolic links are listed as `link`.
- A backup without a file list is left out: `--at` does not pick it, and
  `pool browse` says that the list is incomplete. It says the same when
  something in the pool's `.stversions` cannot be read
  ([what to do](operation.md#58-earlier-versions)).

The column `NOTE`:

| Note | Meaning |
|---|---|
| `Deleted <time>` | the file was deleted at that time. Only shown when that is certain: the hub (or this device, if it makes the backup itself) kept the file's last version after the last backup that has it |
| `Deleted before <time>` | the time of the first backup that no longer has it; it was deleted some time before |
| `Deleted` | it is gone, but no backup tells when yet |
| `Not on this device yet` | it belongs to the pool, but has not arrived here; only without `--at` |

With `--at`, "deleted" means: an older backup has it, the one shown does not.

### Restoring

```bash
blackup pool restore <pool> <path>... (--at <time> | --version <id>)
    [--to <folder> | --in-place | --beside] [--dry-run] [--yes]
```

- `--version <id>` takes exactly that version from `pool versions`.
- `--at <time>`: for **files** the newest version ≤ time from all sources,
  for **folders** the last archive ≤ time (a consistent overall state).
  Time formats: `90s`, `15m`, `2h`, `3d` (that long ago),
  `2026-10-08 18:00`, `2026-10-08` (= 00:00, i.e. the state at the start of
  the day), `today 14:00`, `yesterday 18:00` or RFC 3339. A time typed to
  the minute means the whole minute, as with `pool browse`. The two differ for
  a single file: `pool browse --at` always picks a backup, `restore --at` goes
  by the file's changed time.
- Without `--to`/`--in-place`/`--beside` everything lands in a **new** folder
  `~/blackup-restore/<pool>-<timestamp>/`, with the paths relative to the
  pool (configurable via `restore_dir` in `config.json`). The pool stays
  unchanged.
- `--to <folder>` must be empty or not yet exist and lie **outside of all
  pools** of this device, also when a symlink leads there: what is in the
  folder of a pool goes to all its devices. The same holds for `restore_dir`.
- Several paths, files and folders mixed are allowed; folders come
  recursively with structure. The whole pool (`.`) must stand alone.
- At the end: target, number of files/folders/links, bytes and what was
  skipped (with the reason).
- If the size of the restore is known, blackup checks the free space where it
  goes before anything is written (and keeps 64 MiB in reserve). For a version
  from the hub, the size comes from the list on this device: run `pool browse`
  or `--dry-run` first.
- Only one restore per pool runs at a time.
- At most 1000 skipped entries are named, fewer if their names are very long;
  the rest is counted ("and N more").
- **`the pool folder … is not there (disk not connected?)`:** the pool's folder
  or the marker `.stfolder` in it is missing, for example because its disk is
  not mounted. Then nothing is shown as deleted and nothing is written into the
  pool. States of the past can still be browsed, and restoring to a folder
  outside the pool (`--to` or the default) works for versions from the backup or
  the hub. With `--at` the result then says that versions on this device were
  not considered (`pool_folder_missing` with `--json`): what was restored may be
  older than what the folder has.

### `--beside`: a copy next to the original

```bash
blackup pool restore Projects notes/budget.ods --version backup:Projects-2026-12-18T08:30:00Z --beside
# → Copied next to the original: /home/you/projects/notes/budget_2026-12-18_09-30.ods
```

- Takes exactly one file or folder, not the whole pool. (A copy of the whole
  pool made in the window goes to the Downloads folder or `restore_dir`, never
  into a pool.)
- The name carries the version's time (local): the changed time of a file,
  the time of the state for a folder. It goes before the extension; if the
  name is taken, `_2`, `_3` and so on follow. Nothing is ever overwritten.
- The copy is part of the pool: **it goes to all devices and into the
  backup.** From 1 GB on, blackup therefore asks first; `--yes` answers that
  (and is required without a terminal).
- It appears complete or not at all: it is unpacked in `.stversions`, which
  Syncthing does not sync, and moved to its name in one step. What cannot be
  restored safely is left out and named. If `.stversions` is on another file
  system, use `--to`.
- A folder above that no longer exists is created again.

### `--dry-run`: what would happen

`--dry-run` writes nothing and works with every target:

```
$ blackup pool restore Projects notes --version backup:Projects-2026-12-18T08:30:00Z --in-place --dry-run
Nothing is written now. A restore would do this:
  3 files come back
  2 files get their old content
  40 files are already the same
  1 file stays, although it did not exist then
Size: 120.0 kB (free: 90.0 GB)
It applies on all devices. The current state is kept as an earlier version on this device for up to 7 days, shorter if the file changes often.
```

It also names what cannot be restored and why; with `--in-place` it warns if
syncing is paused, the pool is not in sync or has conflict copies. With `--at`
and one path the first line says which version was chosen (`--at chooses …`);
for several paths the choice comes from the list on this device, and the
restore may choose differently.

### Recipe: find a deleted file

```bash
blackup pool browse Projects --search budget        # where was it?
blackup pool versions Projects notes/budget.ods     # which versions are there?
blackup pool restore Projects notes/budget.ods --version backup:Projects-2026-12-18T08:30:00Z --in-place
```

### Recipe: get a file from yesterday

```bash
blackup pool versions Projects notes/plan.md
blackup pool restore Projects notes/plan.md --at "yesterday 18:00"
# → ~/blackup-restore/Projects-2026-10-09T18-00-00/notes/plan.md
diff ~/blackup-restore/Projects-2026-10-09T18-00-00/notes/plan.md ~/projects/notes/plan.md
```

Instead of `--at`, an ID from the list works too, e.g.
`--version backup:Projects-2026-10-09T16:02:11Z` or
`--version local:notes/plan~20261009-160211.md`.

### Recipe: bring back a deleted folder

```bash
blackup pool versions Projects reports/2025       # points in time of the folder
blackup pool restore Projects reports/2025 --version backup:Projects-2026-10-08T22:00:05Z --in-place
```

If you are unsure, first restore into a new folder without `--in-place` and
look at it (or use `--dry-run`). `--at 2d` instead of `--version` takes the
last archive from before two days ago.

### Recipe: the whole pool state into a new folder

```bash
blackup pool restore Projects . --at "2026-10-08 18:00" --to ~/projects-october
```

### `--in-place`: what happens to the current state

`--in-place` writes back into the pool; Syncthing distributes it to all
devices.

- Every file that gets replaced is first moved by blackup to
  `.stversions/<path>~YYYYMMDD-HHMMSS.<extension>` (Syncthing scheme; if the
  name is taken, the next free second). Afterwards it appears in
  `pool versions` as a `local:` version. `.stversions` is local, so the
  replaced version exists only on the device on which you call `restore`.
  It stays for up to the pool's `--keep-versions` (by default 7 days),
  shorter if the file changes often; with `off` nothing ever cleans it up.
- A file that is the same already (same size and changed time; for a link the
  same target) is not written again and counted as "already the same". So a
  file that was damaged without a change of size or time is not repaired by
  `--in-place`; restore it with `--to`.
- New files are first created completely under a temp name and then renamed
  atomically; the current state never disappears beforehand.
- Files that do not exist in the restored state are **not** deleted, also
  newer ones. An existing folder stays; only files in it are replaced. The
  result is therefore not an exact image of that time.
- Files that the pool ignores by now come back too, if the restored state has
  them. They stay on this device: Syncthing does not send ignored files.
- If it breaks off, the message says how many files were already restored. Run it
  again to finish: those are not written again.
- If `--at` yields the current state for a file, it is skipped ("already
  the current state").

### Recipe: from the laptop via the hub

Once, set the hub on the laptop (creates the restore key
`~/.ssh/blackup_restore`):

```bash
blackup backup remote set <hub>
```

Then, on your machine in a checkout of the repository, authorize the laptop
on the hub (`laptop` is the laptop's SSH target):

```bash
scripts/hub/allow-restore.sh <hub> --client laptop
```

The laptop must also know the **hub's host key** (blackup never asks and
otherwise aborts with "hub not reachable"). Check, and if it is missing,
confirm it by hand once:

```bash
ssh-keygen -F <host>      # shows nothing → host key missing
ssh -i ~/.ssh/blackup_restore -o IdentitiesOnly=yes -T <hub>
#   Compare the fingerprint with the hub's, confirm with "yes"; the error
#   message from remote-serve that follows is normal.
#   Test instance: -i ~/.blackup-test-home/remote/id_ed25519 … blackup-test@<host>
```

From now on `pool versions` on the laptop also shows the `hub:` and
`backup:` versions, and `pool restore` fetches them through the hub (the hub
streams a tar archive, the laptop unpacks it safely). The laptop may only
see pools of which it is currently a member; if it is removed from the pool,
access is gone at once. Nothing else is possible on the hub with that key
(no shell). Details: [`hub.md`](hub.md) section 8.2.

`blackup backup remote show` shows hub and key, `backup remote clear` stops
asking the hub. To lock out: `allow-restore.sh … --client laptop --remove`.

### Browsing and restoring without the hub

*Step by step: [Without the hub](guide/without-the-hub.md)*

A client keeps a copy of its hub's catalogue for each pool. It is fetched when
you run `pool browse`, and also by a `--dry-run`, or a `--beside` without
`--yes`, of a version from the hub (at most once a minute; the list of backups
is only sent again when it has changed). If the hub is not reachable (also:
host key unknown, see above):

- `pool browse`, with `--at` and `--search`, keeps working from that copy and
  says on standard error from when it is: "the hub does not answer; try again
  when it can be reached (the list is from 2026-12-28 18:45)". The date is that
  of the newest backup in the list, not of when it was fetched.
- What lies on this device can be restored as usual (`--version current`,
  `--version local:…`). `hub:` and `backup:` versions need the hub.
- `restore --at` aborts, as it would otherwise silently take an older local
  state.
- `pool versions` shows the local versions with a hint.

Without a copy yet, without a hub set up, or with a hub older than v0.8.0,
`pool browse` shows the folder as it is now and what this device has kept
(deleted folders included, built from the files kept below them), but no
past states. A line on standard error says why.

## 7. Emergencies: using borg directly

*Step by step: [Emergency: files without blackup](guide/emergency.md)*

### On the hub

```bash
eval "$(blackup backup env Projects)"
borg list                                   # archives
borg list ::Projects-2026-10-09T16:02:11Z notes/
mkdir /tmp/r && cd /tmp/r && borg extract ::Projects-2026-10-09T16:02:11Z notes/plan.md
mkdir -p /tmp/mnt && borg mount :: /tmp/mnt && ls /tmp/mnt; borg umount /tmp/mnt
```

`backup env` prints `export` lines: `BORG_REPO`, `BORG_BASE_DIR` (blackup's
own cache), `BORG_PASSCOMMAND` (reads the passphrase file), and for a
Storage Box also `BORG_RSH` (hub key, known host keys only) and
`BORG_REMOTE_PATH=borg-1.4`. The passphrase itself is not in it. borg lives
in the service user's `~/.local/bin/borg`. Paths in the archive are relative
to the pool folder (without `./`); `borg extract` writes into the current
directory, so do **not** call it inside the pool folder. `borg mount`
(mounting archives as folders) needs FUSE (`fusermount`).

Caution: as long as your own borg (especially `borg mount`) holds the
repository, a backup run fails in the meantime (`FAILING`, new attempt
after the backoff). Check `blackup backup status` first (not `RUNNING`),
and run `borg umount` promptly afterwards. Never `borg break-lock` while
blackup is running.

### Without the hub (hub gone, set up anew, from another machine)

What you need: the **passphrase** from the password manager, a **borg 1.4
binary** and an **SSH key** that the sub-account accepts.

1. Get borg 1.4 as a standalone binary (not Ubuntu's apt package, which is
   1.2): `borg-linux-glibc231-x86_64` from the GitHub release 1.4.5, check
   it against the SHA256 sum in `scripts/hub/lib.sh` (`BORG_SHA256`) or the
   GPG signature, `chmod +x`, e.g. as `~/.local/bin/borg`.
2. SSH access: a key of your own that is in the sub-account's
   `<subdir>/.ssh/authorized_keys` (e.g. the laptop's). To add a new one via
   the main account: download the file with
   `sftp -P 23 uNNNNNN@uNNNNNN.your-storagebox.de` (main account password),
   append your own `.pub` line, upload it again, permissions 600
   (`chmod 600 …` in sftp); the other lines stay.
3. Set the environment and read:

   ```bash
   export BORG_RSH='ssh -i ~/.ssh/<own-key>'
   export BORG_REMOTE_PATH=borg-1.4
   ssh -p 23 -i ~/.ssh/<own-key> u000000-sub0@u000000-sub0.your-storagebox.de ls blackup   # test: blackup-test
   #   → one folder per pool (pool ID); which ID belongs to which pool is shown by
   #     `blackup pool list --json` or the archive name in `borg list`
   export BORG_REPO='ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/<pool-id>'   # test: ./blackup-test/
   read -rs BORG_PASSPHRASE && export BORG_PASSPHRASE   # paste the passphrase (not into the history)
   borg list
   borg extract ::<archive> [<path>…]
   ```

4. Only if borg cannot read the repository's key (repository damaged):
   `borg key import --paper "$BORG_REPO"` and type in the paper key from the
   password manager. With `repokey` the key is otherwise in the repository;
   the passphrase is enough.

## 8. Limits

*Step by step: [Limits](guide/limits.md)*

- **The hub is the only backup source.** If it is off for a long time,
  nothing is backed up; Kuma reports that (no more pushes).
- **Whoever takes over the hub** can read the backups and delete them with
  the Storage Box key (the passphrase is on the hub; deliberately accepted,
  not append-only).
- **Shared sub-account:** the hub key can write in the whole sub-account,
  also where other data lies next to the backup.
- **Consistency:** the backup is taken while Syncthing may be writing; quiet
  time and completeness help, a consistent state is guaranteed only without
  `partial_sync`. Git repos are backed up as files.
- **A stolen client** with a restore key can read the pools it is a member of
  (which it has anyway). Remedy: remove the device with
  `blackup pool remove`.
- **Hub not reachable:** on the client only local versions can be restored
  ([see above](#browsing-and-restoring-without-the-hub)). `status`/`notify
  status` then wait up to 15 s for the hub.
- **Restore waits for a running backup** (one borg per device); the first
  backup of a large pool can take hours. The CLI says what it is waiting
  for.
- **The empty guard checks hourly:** that an emptied folder has files again
  is noticed by the hub up to 1 h later (`backup run` at once).
- **NFC/NFD fallback** only for Latin letters with one accent
  (U+00C0 to U+017F); other scripts are found by `pool versions` only as
  typed.
- **ntfy** shows only title and time, **Kuma** only the alarm title; details
  by mail or `notify status`.
- **Space on the Storage Box** is not checked specifically: if it is full,
  `borg create` fails (`FAILING`, alarm after `alarm_after`).
- **A pool folder on a different file system** than the hub's state folder:
  clients do not see its disk space alarm (only on the hub and via the
  channels).
- **Members can lower retention** down to the hub's limits once the hub
  admin has set `allow` (section 4.1); the default `deny` and the notice on
  every change counter this.
- **Replaced versions** from an in-place restore exist only locally in
  `.stversions` and expire after the pool's retention
  (`pool set --keep-versions`).
- **Times after a restore from a backup** have whole seconds. blackup still
  treats such a file as the same version, but to the next backup it has
  changed.
- **Hard links:** Syncthing does not carry them over, so a backup only has
  those made on the backing-up device itself. Of several names of one file in the restored paths, one gets the
  content; the others are refused and named.
- **Between two backups:** something created and deleted in between can only
  be found if this device or the hub kept a version of it. There are no
  checksums: a change that keeps size and changed time is not noticed as a
  new version.
- **`pool browse` and ignored files:** while syncing is paused, or when
  Syncthing cannot list the pool's files, ignored files on this device may
  show. The file count of a folder may include files that this device
  ignores and another member still shares.
- **Memory with very large pools:** the lists are held in memory while they are
  used. With 500 000 files in a pool the daemon needs up to about 1 GiB for
  `pool browse` and the explorer, on the device that makes the backup and on
  each one that browses. What was read of the pool folder is released after a few
  seconds, the merged lists of all backups stay.
- **Paths over 4096 bytes or 512 levels**, and links with a longer target, are
  not in the lists. The list then counts as incomplete (until no backup has
  such a path any more and `backup reindex` was run), the hub's log says how many it left out, and the backup has
  them all the same.
