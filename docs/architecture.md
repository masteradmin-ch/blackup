# blackup architecture

*Deutsch: [architecture.de.md](architecture.de.md)*

This page describes how blackup is built, as implemented in v0.8.1
(Phases 1 to 4: sync core and CLI, hub, backup, GUI). It is the readable
summary with diagrams. Toolchain, make targets, tests and the release
process: [`development.md`](development.md).

## 1. Overview

blackup consists of one binary per machine. The CLI is a plain client: it
talks to the `blackup daemon` over a local Unix socket. The GUI (Phase 4,
§11) is a second client of the same socket. The daemon keeps the books on all
pools of this machine (ledger + local store), decides about joining devices
with the join guard, and continuously computes the desired state of its **own,
separate Syncthing instance**, which it starts as a child process and controls
through its REST API on a private Unix socket (§6). Syncthing does the
actual data transfer to other machines (TLS, P2P, discovery, relay
fallback); blackup itself transfers no payload data.

**Socket location.** The daemon listens on `blackup.sock` in
`$XDG_RUNTIME_DIR` (when absolute and a real folder of the own uid without
group/other bits), else in `/run/user/<uid>` (same check), else in the state
folder;
with `BLACKUP_HOME` always `$BLACKUP_HOME/blackup.sock`. The rule exists
twice with mirrored tests: `internal/config` (`socket.go`) for daemon and
CLI, `gui/src-tauri/src/platform.rs` for the GUI. Clients try the candidates
rule socket, `/run/user/<uid>/blackup.sock`, state folder socket in this
order and use the first that is a socket owned by the own uid and accepts a
connect (others are skipped without connecting; none answers: the first,
for the usual error, but only if it is missing or an own socket, otherwise
an error and no connect). The GUI decides this per connection (requests and every
watch reconnect), so a daemon restarted at the other place is found again.
The daemon itself probes no fallback: `daemon.lock` already prevents a second
daemon.

![Architecture](diagrams/architecture.png)

## 2. Packages

| Package | Responsibility |
|---|---|
| `internal/invite` | encode/decode the invite code, HMAC proof, join and removal-notice labels |
| `internal/ledger` | read/write event logs (append only), merge into `PoolState`; pure logic |
| `internal/pathguard` | normalize paths, reject nested, duplicate or dangerous pool paths |
| `internal/store` | local pool state (`joining`/`member`/`rejected`/`leaving`/`removed`), stored atomically |
| `internal/config` | daemon configuration, XDG paths, test knobs |
| `internal/model` | shared DTOs (pool overview, status) and typed errors (`usage`, `not_found`, `conflict`, `internal`) for pool, api, cli |
| `internal/peeraddr` | validate and normalize fixed device addresses (`Validate`, `Normalize`); used by `ledger`, `config`, `pool` and `cli` |
| `internal/history` | local change history per pool (`<state>/history/<pool-id>.jsonl`), trimming by age/count, gap markers |
| `internal/stats` | transfer statistics per device and "last fully in sync" per member, one local `stats.json` |
| `internal/syncthing` | REST client (interface + HTTP implementation), process supervisor for the Syncthing child process |
| `internal/pool` | use cases (create/join/leave/remove/close/open/ignores), join guard, desired state (`Desire`) and reconciler; all wired in `Manager.Tick` |
| `internal/aside` | keep ignored files that were in the way of a deletion: move them to a set in `.stversions`, list and delete sets ([§7](#ignored-files-in-the-way-of-a-deletion)) |
| `internal/realdir` | open folders below an `os.Root` one by one, through no link and across no mount |
| `internal/daemon` | wires config, Syncthing, `pool.Manager` and the local API, event/reconcile loop, clean shutdown |
| `internal/api` | Unix socket server and typed client (HTTP/JSON), `GET /v1/watch` (SSE) |
| `internal/watch` | change broadcaster for the GUI: summary, fingerprints per topic, revision counter, subscribers (§11) |
| `internal/cli` | commands (cobra), text/`--json` output |
| `internal/conflict` | conflict copies: list, compare, resolve |
| `internal/gitconf` | read and set the two Git settings synced repositories need |
| `internal/update` | look for new releases, replace the installed files, restart the daemon or go back (§12) |
| `internal/pause` | whether this device is paused and until when, stored in `pause.json` (§13) |
| `internal/fsutil` | file system helpers, among them atomic writing (temp file, fsync, rename) |
| `internal/version` | build version |
| `internal/testnet` | tests only: controllable TCP proxy for integration tests |
| `cmd/blackup` | `main` |
| `tygo.yaml` | generator config Go DTOs → TypeScript (`gui/src/lib/gen/model.ts`, §11) |
| `gui/` | the GUI: Tauri 2 shell (`gui/src-tauri`, Rust) and Svelte 5 interface (`gui/src`, TypeScript); see [`gui.md`](gui.md) and §11 |

Phase 3 adds `internal/borg`, `internal/backup`, `internal/notify`,
`internal/versions`, `internal/remote` and `internal/capped` (§10); v0.8
adds `internal/catalogue`.

`pool` depends only on the Syncthing **interface**; reconciler, join guard
and use cases can therefore be unit-tested with a fake, without a real
Syncthing.

## 3. A pool is two Syncthing folders, the ledger lives in the control folder

Each pool maps to a data folder in Syncthing (`bk-<pool-id>`, path = the
folder chosen by the user) and a control folder (`bk-<pool-id>-ctl`, path
under `~/.local/state/blackup/pools/<pool-id>/`). In the control folder every
device writes exclusively to its own file `log/<device-id>.jsonl` (append
only, fsync), so there are never any write conflicts. The pool state
(members, open/closed, secret, exclude list) results from the deterministic
merge of all logs in total order (Lamport clock, device ID, sequence number).

The control folder accepts no deletions from other devices (Syncthing
`ignoreDelete`): logs are never legitimately deleted, and a locally deleted
`log/` (cleanup tool, user) must not delete the logs of all members.
A newly created `log/` and new log files are fsynced together with their
directory entry.

![Ledger](diagrams/ledger.png)

On handling faulty lines when reading a log (`internal/ledger/log.go`):
a duplicate or decreasing `seq` value is discarded (it can no longer
overwrite anything already accepted); a **gap** in the sequence, on the
other hand, is **accepted**, not discarded, because otherwise every later,
valid line of the same device would stay stuck behind the lost line forever.
Both cases are logged with `slog.Warn`. A line over 1 MiB is skipped
(protection against broken or huge lines). Further protective rules,
each with a warning:

- Lines with `seq` or `lamport` above 2^40 (`ledger.MaxSeq`/`MaxLamport`)
  do not count; `Append` returns an error at the limit
  (`ledger.ErrLogLimit`) instead of overflowing.
- Per device the Lamport value must rise strictly with `seq`; a line below
  that is discarded (only a consistency check within one file version, no
  protection against a device that rewrites its log; see §6).
- At most 16 MiB are read per log file, the rest is ignored; `Append`
  refuses as soon as the own log is close to this limit
  (`ledger.ErrLogLimit`) and never writes a line over 1 MiB
  (`ledger.ErrLineTooLong`, e.g. "ignore list too large").
- Once a limit is reached, all actions except `leave` fail with a pointer
  to `leave`; `leave` forgets the pool without `left` (warning, hint to the
  user), after which a new pool can be created on the same folder.

## 4. Joining as a sequence

![Join](diagrams/join-flow.png)

A joining device first creates only the control folder and the join offer;
the data folder only once the ledger lists it as a member (so the exclusions
apply from the first scan). A member to which an unknown device connects
first registers it provisionally, **without** sharing a folder, and checks
its join offer (label `blackup-join:v1:<proof>`, HMAC over secret, pool ID
and the joining device's ID) against the current pool secret. If the pool is
open and the proof is valid, it writes `joined` to its own log; the other
members pick that up automatically from the merged ledger.

**Never restart your own log:** a newly created own log file counts as a
newer version of the old one for Syncthing and would **replace** the complete
copy on all members (a change, not a deletion, so `ignoreDelete` does not
help). Therefore:

- **Own-seq mark:** the store remembers the highest own `seq` per pool
  (`store.Pool.OwnSeq`, updated after every own append and when the own log
  is read). If the next `seq` is not above it (own log deleted or
  truncated), `Append` refuses, for every event type. `status`,
  `pool list` and `pool show` show this as an error; `leave` forgets such a
  pool without writing `left`. Remedy: copy the file
  `pools/<id>/log/<device>.jsonl` from the member whose copy is the most
  complete (highest `seq` in the last line, at least the mark mentioned
  above), or leave. Do not use a copy that ends below it, and no older
  backup: it would overwrite the more complete copy on all members.
- **Gate without own log:** a device without a locally present own log
  (e.g. after rejoining, where the control folder starts empty) may append
  only once the control folder is in sync with a connected member
  (`FolderStatus` "idle", nothing pending, and at least one member
  connected); by then an old own log from a previous membership has
  arrived.

`left` is exempt from the gate only, not from the mark: leaving must always
work. The control folder stays shared while leaving until a member has the
`left`, so a `left` line with `seq` 1 would replace an old log on all
members. Residual risk only directly after rejoining, as long as the old
own log has not arrived yet. `created` is exempt because a new pool starts
without history.

Timeouts: only invalid join offers (wrong or old proof, pool closed) lead to
the device being removed and banned for 10 min (`join_ban_s`); no offer at
all within 60 s means the device is only removed, without a ban, and not
taken in again for a short cool-down (`min(join_probe_timeout_s,
join_ban_s)`). That way a device that has just left, which the members
briefly see as an unknown device without an offer, can rejoin right away;
the cool-down prevents two such devices from endlessly
re-admitting each other. If contact with a member existed but no admission
happened after 120 s, the status becomes `rejected` with an explanation in
`pool show` (the reconciler keeps offering the join until a member admits
the device or the user runs `leave`).

## 5. Lifecycle of a pool on a device

![Lifecycle](diagrams/lifecycle.png)

The status lives in the local store (`internal/store`); `pool.Manager.Tick`
evaluates the transitions on every pass. A `removed` entry stays visible (so
do the files in the data folder) until the user runs `leave`, which deletes
the store entry.

- **Provisionally removed:** if a device knows about its removal only from a
  member's removal notice (not from its own ledger), `removed` is
  provisional (`RemovedNotice` = Lamport of the reported removal): the data
  folder goes, the control folder stays. If the ledger later shows that this
  removal lost against a concurrent one, the device becomes `member` again;
  if the ledger no longer lists the device, or if nothing of the kind
  happened after `removal_notice_s` (from the start, `removed_notice_at` in
  the store), `removed` becomes final. `status` shows the state as "removed
  (provisional)" with a hint.
- **Interrupted leaving:** if the own `left` is in the ledger but the store
  still says `member` (crash between the two steps), the pool goes to
  `leaving`, not `removed`, provided the `left` is not older than the join
  (`JoinedAt`); an older one comes from a previous membership and is treated
  like a removal.
- A second `leave` during `leaving` forgets the pool immediately.
- When forgetting, the `.stfolder` marker of the control, join and notice
  folders is deleted first, then the rest.
- The daemon logs every change to Syncthing at info level; held or paused
  pools and pools whose own log is behind the mark are logged once per
  problem when it appears and when it goes away, and shown as errors in
  `status` and `pool list` (one line per pool below the table) and in
  `pool show`; other problems that recur on every pass (waiting admission,
  pool that cannot be forgotten) are logged only once, then at debug level.

## 6. Security

- The invite code contains the pool secret in plain text: whoever has the
  code is the key holder. The proof (`HMAC-SHA256`) binds the join to the
  joining device's ID: an intercepted proof is useless, because only the
  owner of the device key can connect as that device.
- Unknown devices are tolerated on probation for 60 s
  (`internal/pool/guard.go`). Only a device with an invalid join proof is
  banned (10 min); one without an offer is only removed and rests briefly
  (cool-down). At most 32 candidates at the same time; one more displaces
  the oldest (cool-down, no ban).
- `remove` writes `removed` **before** `secret_rotated`: if two members
  remove each other while disconnected, the removal that comes first in the
  ledger's total order wins; a secret rotation by the loser then no longer
  counts, because at that point it is no longer a member. The other order
  would let the removed device's secret win.
- **Known time window:** after `remove`, the removed device can still
  receive follow-up `secret_rotated` events (and thereby, in theory, see
  new secrets) until the reconcilers of **all** remaining members have
  withdrawn its shares; this does not necessarily happen on all devices at
  the same time. Accepted risk; remedy: close the pool with `pool close`
  after a `remove` until all members have caught up.
- **Removal notice:** a removed device loses the control folder immediately
  and would otherwise never learn that it was removed. Remaining members
  therefore offer it, for `removal_notice_s` (default 7 days), an empty,
  `sendonly` folder `bk-<id>-removed` with the label
  `blackup-removed:v1:<device>=<lamport>,…` (Lamport of the respective
  removal). A device that has been readmitted (new `joined` with a higher
  Lamport than the old `removed`) recognizes such a now outdated notice by
  its label and rejects it, instead of wrongly setting itself to `removed`
  again.
- A concurrent, competing `joined(X)` with a higher Lamport than a
  `removed(X)` deterministically readmits X (the total order decides, not
  the order of arrival).
- **Limits of the ledger:** events are not signed, the writer chooses the
  Lamport values, and Syncthing does not check who writes a file. The upper
  limit (§3) prevents all members from being silently disabled by a single
  line with a huge Lamport. The strictly rising Lamport per device only
  discards contradictory lines within one file version; a device can
  rewrite its log completely at any time. Residual risks: a
  removed device can inject events with an arbitrary Lamport as long as any
  member shares the control folder with it (remedy: close the pool and
  review or recreate it; the real remedy would be signed events); a member
  can block further appending with a value at the upper limit (loud, not
  silent); the 16 MiB limit applies per file, not to the number of logs.
- `#include` in exclude patterns of other members is discarded, even behind
  an embedded line break (patterns are split into lines first).
- **Daemon and Syncthing:** `daemon.lock` (`flock`) is taken before
  the socket check so that two daemons never control the same home. Every
  (re)start of Syncthing gets a fresh API key; the client asks the
  supervisor for the credentials on every request. The API's device ID is
  checked at startup against `syncthing device-id` (certificate) and then
  pinned via the response header `X-Syncthing-Id`, so a foreign process in
  Syncthing's place is noticed immediately. Only control-relevant events
  trigger an immediate reconcile (pending devices/folders, connections,
  folder errors, events of the control/join/notice folders); data folder
  events wait for the 30 s tick. `SIGTERM` during startup ends with exit
  code 0.
- File permissions: control/state folders `0700`, store/config/ledger files
  `0600`, API socket `0600`. Syncthing's own GUI/API runs only on the Unix
  socket `<syncthing-home>/gui.sock` (0600, inside the 0700 home), never on
  TCP: without a GUI password Syncthing would otherwise give every local
  user access with just the CSRF token of the start page. The API key is
  passed to the child process through the environment variable
  `STGUIAPIKEY` (not as a command line argument, so it does not show up in
  the process list), together with `STMONITORED=yes` (Syncthing 2.1.3 then
  runs as a single process instead of forking itself) and `STNOUPGRADE=1`.

## 7. Data safety

- Joining never deletes anything: the target folder may be empty or filled;
  Syncthing reconciles: identical files are not transferred, files only in
  the pool are downloaded, files only local are uploaded, differing files
  are treated as a conflict (the newer one under the original name, the
  older one kept as `*.sync-conflict-<date>-<device>`).
- Deleted/overwritten files go by default for 7 days (`staggered`,
  `maxAge=604800`; changeable locally per pool with
  `blackup pool set <pool> --keep-versions <duration>|off`) to `.stversions`
  in the data folder. Conflict copies are never deleted (`maxConflicts: -1`;
  Syncthing's default would be 10).
- Conflict copies are resolved only on request (API level 3):
  the user keeps the current file or the copy, never both under one name.
  The discarded file is moved into `.stversions` (nothing is deleted or
  overwritten): a discarded copy under its own name, a replaced current file
  under the current name. Several copies of one file therefore never share a
  version series, which Syncthing's staggered cleanup would thin to one
  version per interval; they expire with the pool's version retention like
  any version. The version list of a file includes its kept conflict copies,
  and restoring one brings it back as the conflict copy. Copies of
  Syncthing's own files (`.stignore`, `.stfolder`, `.stversions`, temp files)
  are neither listed nor resolved, and resolves of one pool are serialized. Per item, size and mtime of both sides must
  match what the caller saw, otherwise it is skipped as `changed`; a bulk
  "take copy" skips copies that share one current file (`ambiguous`); if
  the second rename fails the current file is put back. Every resolved copy
  is written to the local pool history (action `resolved`, unsynced), and
  the conflict count is refreshed at once.
- The conflict list names the device that made the version in use only if
  that is certain (`pool.madeByWinner`). Syncthing puts the short ID of the
  *winning* device into the copy's name; that device still counts as the
  author only if Syncthing's own records say it changed the file last, before
  the copy was made, and the file on disk is the recorded one. In any doubt
  no device is named. The daemon also gives the number of files (several
  copies of one file count once), the version retention, whether both sides
  are identical, and whether a file belongs to a Git repository (its index,
  or anything else in `.git`), so CLI and GUI say the same.
- An existing, differing `.stignore` in the join folder is saved to
  `<state>/ignore-backups/<pool-id>.stignore` (not in the pool folder, so it
  is not synced along) before blackup writes its own.
- Pools with an unreadable ledger or invite code are **held**: their
  Syncthing folders are neither changed nor deleted until they are readable
  again (`Manager.views`, `hold` set in `Desired`). That way a temporarily
  broken or not yet synced control folder never causes data loss in other
  pools. A member, leaving or provisionally removed pool whose ledger
  contains no log at all any more is held as well.
- Path protection (`internal/pathguard`): no pool inside a pool, no pool
  around a pool, no duplicate path (also resolved through symlinks), no
  system or blackup-owned folders. If a conflict only becomes visible at
  runtime (e.g. a symlink re-pointed afterwards), the reconciler pauses just
  that one data folder instead of syncing it.
- The `.stfolder` marker stops a folder whose disk disappears, so there is
  no mass deletion on other pools.

### Ignored files in the way of a deletion

A folder is deleted, renamed or moved on another device, and here it holds
files that the pool ignores. They may be the only copies there are.

**No `(?d)`.** In front of an ignore pattern it allows Syncthing to delete such
files along with the folder. Up to v0.8.0 nearly every line had it. Now `.stignore`
gets it only in front of 13 throwaway names (`node_modules`, `.cache` …; `throwaway`
in `internal/pool/ignorelist.go`), and only if the stored line has it; a line
that a user adds is stored without. The list in the ledger is not rewritten:
there is nothing to migrate, an updated device is protected, and older
ones go on as before, which includes deleting. CLI, API and GUI show the lines
without `(?d)`, and saving a list keeps the stored form of the lines it still has.

**Report, move, retry** (`internal/pool/clearway.go`, at the end of each
`Manager.Tick`, outside its lock):

1. Without `(?d)` Syncthing keeps the folder and reports "contains ignored
   files" in `folder/errors`. The report must stand for 5 s.
2. What is in the folder is listed, the folder is scanned, the errors are read
   again, and each entry is looked up in Syncthing's database. Only what is
   ignored, or unknown there, is moved, and only if it was in the list with the same
   inode: a file written after the scan walked by, for example by a restore, is
   unknown, too. It waits for the next scan. A shared file or an entry with an error
   of its own stays, and so does all in a folder that Syncthing could not read. A
   second scan, of `.stfolder`, costs nothing and shows that the first one was not
   cut short: Syncthing does that without an error when it starts the folder anew. If the list has
   exceptions (`!`), ignored folders are cleared file by file.
3. `internal/aside` moves each entry as a whole to
   `.stversions/.blackup-ignored/<UTC time>/<old path>`: one rename that replaces
   nothing, so size does not matter. It follows no link and moves nothing that
   has a mount in it. If it is not possible, all stays, the pool shows why,
   and it is tried again after 10 minutes.
4. Syncthing deletes the folder at its own next try. Its timer starts at one
   minute and doubles after each failure, up to about an hour. A scan does not
   bring that forward, so blackup asks for none.

Nothing happens while the device is paused, after the pool was left, or
without `.stfolder`.

**In `.stversions`**, because it is on the same file system, not synced and in
no backup. Syncthing's hourly cleanup also comes by there and deletes files whose path
looks like that of a version (`a~20261231-115229.txt`); these get the suffix
`.kept`. The version lists leave the folder out. `<state>/aside.json` records
which deleted folders a set belongs to. The hint `ignored:<pool-id>` is about the
newest set. A later set raises a new one, unless hints of the last 24 hours have
named its folders already: a program that goes on writing into a deleted folder
makes a new set every few minutes.

**Sweep.** Once an hour sets are deleted that are older than the pool's version
retention, or than 7 days where that is 0: nobody chose to delete these files.
The oldest goes first, so that the one the hint is about stays longest. Files that
look like versions stay: they belong to a pool folder called `.blackup-ignored`,
and Syncthing deletes them. The first
look after a start deletes nothing.

**The clock rule** (`strictClock`). A device's clock that jumps ahead would make
every set look old. So the sweep does not read it directly: it goes on from
its own last time, by the time since boot, which also counts sleep. If the
device's clock has been ahead of that for 24 hours, the sweep's time goes forward by
the least it was ahead in these hours.
Sets dated in the future stay. The first time after a start has nothing to be
compared with and is believed.

## 8. Tests

The tests come in layers: Go unit tests without Syncthing (`pool` depends
only on the Syncthing interface, so reconciler, join guard and use cases run
against a fake), integration tests with complete nodes and a controllable TCP
proxy (`test/integration/`, scenarios H1–H9 for the hub, B1–B11 for backup and
restore, W1–W2 for the watch stream, R1–R2 for remote settings), GUI unit
tests (vitest, `cargo test`), WebDriver tests against a debug build
(`make gui-e2e`), the desktop end-to-end suite against the real AppImage
(`make gui-desktop-e2e`) and manual tests on real machines. Commands,
prerequisites, CI and the gates before a merge or release:
[`development.md`](development.md#4-test-layers).

<a id="9-hub-adressen-verlauf-und-statistik"></a>

## 9. Hub, addresses, history and statistics

Phase 2 adds a permanently running node and three evaluations that apply to
**every** device, not just the hub.

### Hub = ordinary member

![Hub](diagrams/hub.png)

In the code the hub is not a special case: it is a device that runs
permanently and announces a fixed address. Two devices A and B that are never
online at the same time still synchronize, because both connect to the hub
whenever they are online: A changes → the hub picks it up immediately → A
goes offline → B comes online → fetches everything from the hub
(store-and-forward, no live path between A and B needed).

### Fixed addresses (`addresses_set`)

Every device can announce its own fixed addresses in the pool ledger
(`blackup device addresses set …`, event type `addresses_set`, only the
writer's own addresses, the last event per device wins). For every other
device the reconciler sets:

- if the local `config.json` has `peer_addresses` for this device, **only
  these**; they **replace** ledger addresses and `dynamic` (no union; local
  override, e.g. for tests with a proxy);
- otherwise the union of this device's ledger addresses from all pools it is
  a member of (sorted, deduplicated, at most 8), plus `dynamic`.

Discovery and relays stay active in addition. That way a client finds the
hub even without discovery, once the hub has set its public address.

### Transport: QUIC before TCP

The daemon sets Syncthing's connection priorities (lower wins): QUIC LAN 5,
TCP LAN 10, QUIC WAN 15, TCP WAN 30, upgrade threshold 0 (relay stays at
Syncthing's 50). TCP notices a dead connection only after a fixed 300 s +
150 s inside Syncthing, so a peer whose IP changed (network switch, standby)
stayed offline for 5 to 7.5 minutes; QUIC notices after 30 s and can migrate.
Measured on 18.10.2026: reconnect median 2 s (max 99 s) with QUIC against
280 to 370 s with TCP. If UDP is blocked, Syncthing falls back to TCP after
about 45 s (a cold start without UDP connects via TCP in about 5 s). Cost:
about 10 % less throughput and more CPU per byte, accepted. Values in
`internal/daemon/daemon.go` (`SyncthingOptions`).

### Sync state per member

`pool show`/`status`/`pool list` show for every other member whether it is
online, when it was last seen and whether it has everything (`completion`),
from Syncthing's `Completion` query against that member's **last known
index**; for a disconnected device this answers "did it have everything when
it was last online?". One REST call per other member and pool, only when
asked (not on the 30 s tick); the column `UP-TO-DATE` (`status`/`pool list`)
summarizes this as "other members with `completion` = 100 / other members in
total". All of these display calls of one command share a 5 s deadline: if
Syncthing hangs, the fields stay unknown instead of blocking the
daemon.

**Freshly admitted pool.** The pool log arrives before the other members'
index of the data folder; in between Syncthing reports the data folder idle
with an empty global state, which would read as 100 %. So a pool that this
device was admitted to **in this daemon run** shows completion 0 as long as
Syncthing knows no content for it (no files, directories, symlinks or bytes
in the global state); an idle folder then shows state `sync-waiting` (other
states such as scanning or error stay as they are), and the pool counts as
not complete for the backup. This ends for good once any content is known,
once the pool has no other member, or once another member has been connected
and sharing the folder (`remoteState` valid) for 20 s without content, which
means the pool is empty (an empty folder sends no index). The 20 s count
from the latest of the admission, the start of the member's current
connection (Syncthing's `startedAt`) and, if a look saw it not connected or
not sharing, the first look that sees it valid again (without a `startedAt`:
at the earliest from the first valid look); a look that cannot tell (failed
query, empty `remoteState`, member not listed) changes nothing. They are
checked only when a display or the backup scheduler asks
for the pool, so the first look long after joining an empty pool already
shows it in sync. Limits: a partial index (content known, later index
batches still on their way) is not covered; joining into a non-empty folder
is not covered either (the own files make the global state non-empty, as
before); the member that ends the wait may itself have nothing yet (for
example it joined while the member with the content was offline), and the
20 s are a heuristic (a first index batch that takes longer over a very slow
or busy link is not waited for): in both cases the pool shows what Syncthing
reports, as before; a device admitted while no other member is connected
keeps showing `sync-waiting` until one connects; after a daemon restart the
rule no longer applies to that pool (`internal/pool/contentwait.go`).

### History (`blackup pool history`)

A reader on the side (`internal/history`) reads `LocalChangeDetected`/
`RemoteChangeDetected` from Syncthing's event stream without triggering a
reconcile itself, and keeps **one** own `since` cursor for all pools
(separate from the main loop's cursor); events are assigned to the pool by
folder ID. Each entry lands in `<state>/history/<pool-id>.jsonl` (30
days/10,000 entries, trimmed at 20 % overshoot). An entry `action: gap`
marks incompleteness honestly instead of hiding it: after an unexpected
restart (events from the running poll are discarded, since they could belong
to the old or the new process), on a write error, or when a poll hits the
server-side cap of 1000 events (more missed changes between two polls than
this cap can no longer be reconstructed). On a mere poll failure the reader
continues with the same event ID instead of writing entries twice.

### Statistics (`blackup stats`, `blackup pool stats`)

Syncthing counts bytes per connection only since it was last established;
the daemon therefore adds up the increments every minute in
`<state>/stats.json` (90 days of daily values). A drop of the counter (a
restart **or** a real disconnect) is treated like a restart:
the new, lower value counts in full from then on, and the increment since the
last sample before the disconnect is lost. If a connection is dropped and
re-established between two samples and the new counter is already above the
last measured value R at the next sample, the daemon detects no drop, and up
to R bytes are lost (bounded, rare; the statistics are a display, not
billing). "Last fully in sync" per member is queried on the tick only for
**connected** members (disconnected ones do not change anyway) and shown in
`pool show` as "LAST SYNCED".

### Pool events (`blackup pool events`)

`ledger.MergeTrace` additionally returns for every event whether and why it
did not count in the merge, with exactly the texts from `internal/ledger`
(`author was not a member at that time`, `invalid data`, `device was not a
member`, `before the pool was created`, `pool already created`, `unknown
event type`); `pool events` thereby shows the ledger readably in total
order. The pool secret is never printed: for `created` and `secret_rotated`,
`describeEvent` deliberately does not even read the event's payload (a
structural guarantee, not just "is not formatted").

<a id="10-backup-benachrichtigungen-versionen"></a>

## 10. Backup, notifications, versions

Phase 3 adds three things that, like the hub, exist **without
hub special logic** in the code: a device backs up if `backup init` ran
there; it reports if channels are set up there; it asks a hub if
`backup remote set` ran there. Usage: [`backup.md`](backup.md), hub
operation: [`hub.md`](hub.md) section 8.

### Packages

| Package | Responsibility |
|---|---|
| `internal/borg` | interface `Borg` and `Exec` (calls borg 1.4.5: environment, `--log-json`, return codes, error classes "configuration"/"lock"/"transient"), archive names, target URLs, exclusions (`Excludes`, `IsInternal`); `borgfake` as in-memory borg for tests with real prune semantics |
| `internal/backup` | `backup.json`, passphrase, status and run log per pool; `Decide` (pure state machine: back up now / wait / pause); `Runner` (one pass create → prune → compact with empty/shrink guard and lock rule); `Index` (file list per archive); `Manager` (tick loop, API, alarms, borg slot); `Catalogues` (keeps one catalogue per pool in step with the index) |
| `internal/catalogue` | the merged list of all archives of a pool: structure, incremental update, compact encoding with limits, revision; knows neither index nor versions |
| `internal/notify` | `notify.json`; `Center` (alarms, `alarms.jsonl`, report once, acknowledge, resolve, history); `Outbox` (delivery with retry, independent per channel); channels ntfy, mail, Kuma; disk space and "not seen" checks; `Service` (tick, Kuma state, API) |
| `internal/versions` | version lists from `.stversions`, catalogue and hub; the explorer (states, folders, search, history); the device's copy of the hub's catalogue; `--at` selection; restore preview, restore jobs, copy beside the original; `Extract` (hardened tar extractor via `os.Root`); `Service` for all of this, hub connection (`remote.json`, `HubCall`) and the hub side of `remote-serve` |
| `internal/remote` | client ↔ hub protocol: encode/validate requests (`Encode`, `Decode`, `Validate`), ssh client, `Server` with membership check and alarm filter |
| `internal/capped` | buffer with an upper limit for answers from the hub |

`pool` gives the backup per pool the membership, "locally complete" and the
last change (`BackupPools`), and the hub the membership check (`IsMember`,
`PoolsOf`). The API is split into four services (`Service`, `BackupService`,
`NotifyService`, `VersionService`); a service that could not start is
missing, and its routes answer "… is not available" instead of stopping the
daemon.

### Data flow backup: tick → Decide → Runner → Index

```
backup.Manager.Loop (every minute, backup_tick_s)
  └─ BackupPools (deadline 30 s): member? complete? last change?
       └─ Decide(status, settings, pool, now) → run | wait | pause
            └─ Runner (in the borg slot, ≥ 1 s after the last run)
                 ├─ empty guard → SUSPICIOUS, no borg
                 ├─ InRun from an aborted run → break-lock
                 ├─ borg create  (archive <pool>-<UTC>, exclusions)
                 ├─ Index.Write  (file list of the new archive) → Catalogues.Added
                 ├─ shrink guard → suspend prune, SUSPICIOUS
                 ├─ borg prune   → Index.Remove → Catalogues.Dropped
                 ├─ borg compact (at most every 7 days)
                 └─ borg list    → Catalogues.Reconciled (archives without a list)
            └─ status, run log, alarms (Center.Sync "backup:")
```

After every run the manager re-reads settings and the pool list, so a long
run does not keep deciding on an old state. A pool that disappears from the
list becomes `DISABLED` (its alarms resolve). The **borg slot** (a channel
with room for one job) ensures that only one borg runs per device at a
time: backup, `enable`, `reindex` and the export for a restore wait for each
other; `Busy()` names the running job. On shutdown: cancel the backup
context (borg gets SIGINT), stop notify, close the API, wait up to 35 s for
borg (the unit gives the daemon `TimeoutStopSec=120` for this). The backup
alarms are re-evaluated after every run and additionally every minute (own
goroutine next to `Loop`), so an hours-long run does not hold up an alarm of
another pool.

borg runs with `TZ=UTC`, `LANG=C.UTF-8`, `BORG_EXIT_CODES=legacy`, its own
`BORG_BASE_DIR`, without inherited `BORG_*` variables, the passphrase via
`BORG_PASSPHRASE_FD=3`; for `ssh://` targets additionally `BORG_RSH` (only
the hub key, `BatchMode`, `StrictHostKeyChecking=yes`) and
`BORG_REMOTE_PATH` (default `borg-1.4`).

### Data flow notifications: checks → Center → Outbox → channels

```
Checker (Sync per key prefix)            Center (alarms.jsonl)         Outbox → channels
  backup.Manager       "backup:"  ─┐
  disk space (statfs)  "disk:"    ─┤→ new / resolved / reminder ─→ per channel in parallel:
  not seen             "stale:"   ─┤                                ntfy, mail (retry
  ignored files kept   "ignored:" ─┤                                1/5/15 min, hourly, 24 h)
  own problems         "notify:"  ─┘
                                     └→ oldest unresolved alarm ─→ Kuma up/down
                                                                     (every 10 min + on change)
```

Each checker reports the complete state of its keys with `Sync(prefix,
current conditions)`; the Center creates new alarms, resolves vanished ones
and writes every event (`raise`, `ack`, `resolve`, `remind`, `notified`) to
`alarms.jsonl`. The Outbox delivers per channel and reports every delivery
back (`notified`); at startup the Center re-sends what is younger than 24 h
and not yet delivered to a channel. A channel that hangs or fails does not
hold up the others.

### Data flow versions and restore

`pool versions` collects versions from `.stversions` (local), from the
**catalogue** (on the backing-up device, so no Storage Box access while
listing) and, on a client with a hub, from the hub. Identical file versions
in several archives are one row; "identical" is size and changed time, where
a difference of up to 1 µs (borg rounds in its lists) or cut-off seconds (in
what borg exports) do not count. `pool restore` plans one source per path
(local file, archive, hub) and sends each as a **tar stream** through
`Extract`: local versions via `archive/tar` (through the pool's `os.Root`,
symlinks as symlinks, never through symlinked folders), archives via `borg
export-tar`, hub and archive versions on the client via ssh.

### The catalogue

The archive index has one full file list per archive, mostly with the same
content. The catalogue merges them: every distinct version of a path, with
the archives it occurs in, and the archives with their times. It lives in
`<state>/backup/catalogue/<pool-id>.cat` on the device that makes the backup
and is **derived**: if it is missing, damaged or of another format it is
built again from the index, never repaired. Every access compares it with the
index; a backup, prune or reindex updates it, without reading all lists again
after an ordinary backup. During a reindex the previous one is served. After
an update the daemon builds missing catalogues in the background. A failure
here is logged and never makes a backup fail.

An archive without a readable list is *unknown*: its state is not offered,
and its gap never dates a deletion. If archives may exist that nothing names
(after a rebuild, an aborted run or a surprise in the index), the catalogue
is marked *incomplete* until it has been compared with the repository, and the
list counts as incomplete for as long as any archive is unknown. Every backup
run compares it; after its start the daemon does so once for each incomplete
catalogue, as soon as no borg job runs.

Limits hold wherever a list is made, sent or received: paths and link targets of
4096 bytes, 512 levels, archive names of 200 bytes, 2 million versions, 2 million
folders and 256 MiB unpacked. Single entries over them are left out (logged, and
the list counts as incomplete; the number is kept beside the catalogue file in
`<pool-id>.cat.leftout`), a list over them is refused as too large. In memory a list at the limit takes
about 1 GiB; that is also what the daemon needs for a pool with 500 000 files.

### The device's copy

A client of a hub asks it with the operation `catalogue` (pool and the
revision it already has). The answer is "unchanged" or the whole catalogue,
compressed, and in both cases the versions the hub keeps in `.stversions`,
each with whether the file still exists there. The client checks the answer
like any other from the hub (clean paths, limits; 64 MiB at most); a bad one
is dropped and the old copy stays. The copy is
`<state>/catalogue/<pool-id>.json` and names the hub it came from. The hub is
asked only on request (`pool browse`, the explorer's state list, a restore
preview that concerns the hub), at most once a minute per pool;
`pool versions` and `pool restore` ask the hub's `versions` and `export`
directly.

### Explorer, preview and restores

`pool browse` and the explorer's routes answer from the catalogue (or the
copy) and the versions kept here: `POST /v1/explorer/states`, `browse` and
`history`. "Now" is this device's disk, together with Syncthing's tree of the
pool to tell deleted from not yet received. Syncthing refuses the tree (HTTP
500) while the folder is paused, and has done so at other times for reasons that
are not known; then the disk alone decides. If the pool folder or its
`.stfolder` is missing, "now", history and every restore into the pool are
refused with the code `pool_folder_missing`. `POST /v1/restore/preview` runs
the rules of `Extract` without writing. `POST /v1/restore/start` runs a
restore as a job that belongs to the daemon, not to the request; `GET
/v1/restore/job` and `POST /v1/restore/cancel` follow and end it (the state
of a job is not part of the watch stream). Per pool only one restore runs,
whether as a job or through `POST /v1/restore`. The last job of a pool is
kept until the daemon restarts. A failed job has a code beside its text where
there is one (`error_code`), and so has each skipped or refused entry
(`skipped_entries`, `refused_entries`: path, code and text of the same entries
as in `skipped` and `reasons`). A copy whose target lies in the folder of
any pool is refused with the code `inside_pool`, checked again when the restore
starts; one that blackup may not write fails with `no_permission`. With
`new_folder` the restore makes the target itself and fails with `target_exists`
if the name is taken.

A **copy beside the original** is unpacked in
`.stversions/.blackup-restore-<random>/` inside the pool: Syncthing does not
scan `.stversions` and the backup excludes it. It is normally on the pool's
file system, so the finished copy gets its name by one rename that replaces
nothing; otherwise the copy is refused. Because Syncthing's cleanup of old versions also visits this folder,
files whose path looks like a kept version keep a temporary name until the
copy is complete and folders hold a placeholder. A check before the copy gets
its name fails the restore if something was removed; a last one after the
rename only names what is missing. At its start the daemon removes the
working folders that are older than itself: a restore belongs to one daemon, so
none of them is in use. Only a folder with the exact name blackup makes and its
placeholder file in it counts as one.

### Client via the hub: client → ssh → remote-serve → daemon

```
Client (pool versions/browse/restore, notify status/history/ack)
  └─ ssh -i <restore-key> -T <hub> "blackup-remote-v1 <base64url-JSON>"
       Hub: authorized_keys command="… blackup remote-serve --device <id>",restrict
         └─ remote-serve: reads only SSH_ORIGINAL_COMMAND, validates, calls the local daemon
              └─ remote.Server.Serve: member? → versions | catalogue | export | alarms | alarm-history | ack | info | backup-info | backup-set
                   └─ export: borg export-tar or tar from .stversions → stdout → client → Extract
```

The client resolves `--at` itself and requests a concrete version (`hub:…`
or `backup:…`); the hub never asks a hub of its own. Deadlines: ssh
`ConnectTimeout=5`, `ServerAliveInterval=15` ×3; alarms 15 s, version lists
120 s, an export has no overall deadline. If the hub writes nothing more to
a client that is not reading for 2 min, it aborts the export and frees the
borg slot; `remote-serve` ends after 3 min at the latest. The operations
`backup-info` and `backup-set` are described in §11.

### Files

| Location (under `<state>`, directly below it with `BLACKUP_HOME`) | Content |
|---|---|
| `backup/backup.json` | target, SSH key, `remote_path`, defaults, per pool `enabled` + deviations |
| `backup/passphrase` | passphrase (32 random bytes, base64url) |
| `backup/status/<pool-id>.json` | state, last run/success, error, archives, size, markers (`in_run`, `shrink_hold`, `index_stale`, `next_attempt`, `last_compact`) |
| `backup/runs/<pool-id>.jsonl` | run log (last 2000 runs) |
| `backup/catalogue/<pool-id>.cat` | catalogue of a pool, derived from the index ([above](#the-catalogue)) |
| `backup/index/<pool-id>/<16 hex>.jsonl.gz` | file list of one archive: name = first 16 hex characters of sha256(archive name); header line with archive name and time, check line `#blackup-index-end items=… gz=…` at the end |
| `backup/borg/` | `BORG_BASE_DIR` (cache, security folder) |
| `notify/notify.json` | channels, event selection, `alarm_after`, `disk_min_free`, reminder, "not seen" per device; secrets only as file paths |
| `notify/alarms.jsonl` | alarm events, append only; resolved alarms older than 365 days are compacted at startup |
| `notify/ntfy-topic` | topic generated with `--generate-topic` |
| `remote/remote.json` | a client's hub target (`backup remote set`) |
| `catalogue/<pool-id>.json` | a client's copy of its hub's list of earlier versions of a pool (file names included), with the hub it came from; deleted with the hub setting or when the pool is left |
| `remote/id_ed25519` | restore key, only with `BLACKUP_HOME`; otherwise `~/.ssh/blackup_restore` |
| `backup/remote-settings.json` | hub only: the remote-settings switch and its lower limits (§11) |

Folders 0700, files 0600. A broken `backup.json`, `notify.json` or
`alarms.jsonl` never stops the daemon: backup and notifications continue in
a reduced mode and report this as an alarm (`backup:config-file`,
`notify:config-file`, `notify:alarm-log`); sync comes first. An unreadable
status file stops only its pool (alarm `backup:<pool-id>:status`), the others
keep running.

### Security boundaries

- **Forced command:** a client's restore key is on the hub only with
  `command="env XDG_RUNTIME_DIR=… [BLACKUP_HOME=…] <binary> remote-serve
  --device <id>",restrict`: no shell, no forwarding, no pty. `remote-serve`
  reads only `SSH_ORIGINAL_COMMAND`.
- **Strict request validation** (`remote.Validate`, on both sides): base64url
  without padding, at most 64 KiB, only the fields of the respective
  operation, pool ID format, paths exactly `CleanRel`-clean (no `..`,
  nothing absolute, not `.stversions`/`.stfolder`), version IDs against a
  fixed pattern, `--at` is rejected (the client resolves it).
- **Membership check on every request:** `versions`/`catalogue`/`export` only for pools
  of which the device is **currently** a member according to the hub's
  ledger; the pool is looked up by exact ID (no name comparison). A client
  sees alarms only for its pools, its own "not seen" hint and a fixed list
  of general hub alarms; `ack` affects only visible alarms and only locally
  (never passed on to the hub's hub).
- **Load:** at most 3 `versions`/`catalogue`/`export` at the same time per hub, a `catalogue` answer for 3 minutes at most; more are
  rejected immediately with "busy".
- **Channels encrypted only:** ntfy and Kuma URLs only `https://` (`http://`
  only to loopback); channel titles (ntfy) contain no paths.
- **Secrets stay on the hub:** passphrase and Storage Box key never leave
  it; channel secrets never appear in logs, error texts (redacted,
  shortened) or `--json` output of other commands.
- **borg arguments:** paths from the client come after `--` and as
  `pp:<path>` to `borg export-tar` (no option, no pattern).
- **`os.Root` when extracting:** `Extract` writes exclusively through
  `os.OpenRoot(target)`; no absolute paths, no `..`, nothing through
  symlinks, no symlinks out of the target or into `.stversions`/`.stfolder`,
  no device files/hardlinks/sparse entries, an aborted stream (without the
  tar end marker) is an error. In place, nothing is ever deleted: the new
  file is written completely without a name (`O_TMPFILE`) in its folder and then
  gets it in one step that replaces nothing. Syncthing deletes everything with its
  temporary names from a folder that was deleted on another device, so such a name
  would not be safe there; a folder that goes meanwhile is made again. If a file
  is there, the new one gets the name `.syncthing.<name>.<random>.tmp` for a
  moment, the old one is saved to `.stversions` by hardlink, then the new one is
  renamed over it atomically. On a file system without `O_TMPFILE` the new file is
  written under that name from the start.
- **Target outside of all pools:** a restore without `--in-place` or `--beside`
  refuses any target inside the folder of a pool, this one or another (also
  written through symlinks, or where the folder is not there).

## 11. GUI

Phase 4 adds a desktop GUI as a second
client of the local daemon. Usage and installation: [`gui.md`](gui.md). Like
the CLI, the GUI has no business logic of its own: everything it does, the
CLI can do too, and the daemon checks every input.

### Components

```
┌──────────── blackup-gui (Tauri 2) ─────────────┐
│ Svelte 5 + TS: views, stores, tray menu         │
│   └ lib/api.ts  ← types generated from Go DTOs  │
│        │ invoke("api", …) / Channel("watch")    │
│ Rust shell: socket forwarder, watch stream,     │
│   tray, notifications, autostart,               │
│   single instance, daemon start                 │
└────────────────────┬────────────────────────────┘
                     │ HTTP/JSON over Unix socket
┌────────────────────▼────────────────────────────┐
│ blackup daemon (Go)                             │
│   + GET /v1/watch, + api_level in /v1/status    │
│   + remote operations for backup settings       │
└─────────────────────────────────────────────────┘
```

The GUI lives in the same repository under `gui/` (`gui/src` Svelte,
`gui/src-tauri` Rust). The generator `tygo` (`tygo.yaml`, `make gen-ts`)
writes `gui/src/lib/gen/model.ts` from `internal/model`; the file is checked
in and never edited by hand, and `make check-gen` fails when it differs from
the Go code.

### Data flow: watch

The GUI does not poll. The daemon announces changes on `GET /v1/watch`
(server-sent events):

```
trigger                      coalesce       evaluate                      distribute
 reconcile tick          ─┐
 mutating API request    ─┼→ 500 ms window → fingerprint per topic ──────→ revision +1,
 (POST/PUT/DELETE)        │                  (hash of canonical JSON)       event to all
 alarm raised/resolved/   ─┘                  status pools conflicts         subscribers (SSE)
 acknowledged                                 alarms backup                          │
                                                                                     ▼
Rust shell: SSE connection ─→ Tauri channel ─→ Svelte stores (reload the topics named) ─→ views, tray
```

- **Summary** (`model.WatchSummary`): `overall` is `ok`, `syncing`,
  `problem` or `paused` (`paused` beats `problem` beats `syncing` beats `ok`,
  §13), plus the counters
  `pools`, `syncing_pools`, `conflicts`, `alarms_unacked` and a short list
  `problems`, so the tray tooltip and the notifications need no further
  request. Only unacknowledged alarms of severity `alarm` count; hints never
  turn the tray orange. "Not running" is known only to the GUI (stream
  unreachable). The summary knows only this device's alarms; the GUI asks for those of the
  hub every 5 minutes and adds the unacknowledged ones to the overview and the tray.
- **Topics** are exactly `status`, `pools`, `conflicts`, `alarms`, `backup`.
  When at least one fingerprint changes, the revision increases by 1 and
  every subscriber gets an event naming the changed topics.
- **Evaluation costs nothing:** it starts nothing expensive (no file system
  scan, no hub request) and reads only existing state. Conflict copies are
  counted by a background walk at most once per 60 s (poked by every
  reconcile tick); the evaluation reads only the cached counts. Alarms in
  the summary are this device's own; hub alarms are not part of `watch`.
- **Protocol:** `event: change` with `data: {"boot":"…","rev":42,"topics":[…],"summary":{…}}`.
  The first event after connecting carries the current state and all
  topics. `boot` is 16 random hex characters per daemon start; on a new
  `boot` the GUI reloads everything. A comment `: ping` every 15 s is the
  heartbeat. At most 8 concurrent subscribers (the 9th gets `conflict`);
  per subscriber only the newest event is buffered, with the topics merged.
  On daemon shutdown all streams are closed, so shutdown is not delayed by
  open streams.
- **Rust side:** the shell holds the SSE connection and passes events to the
  UI through a Tauri channel. On loss the state is "daemon down", with
  reconnect backoff 0.5 s, 1 s, 2 s, 4 s, 8 s, then 10 s at most; a
  connection without any bytes for 45 s counts as dead. After a reconnect
  or a new `boot`, all stores reload.

### API level

`StatusView` carries `api_level` (integer). Daemons before Phase 4 do not
send the field, which counts as level 1. Phase 4 sets level 2 (`/v1/watch`,
remote settings, `model.APILevel`), v0.5 level 3 (resolving conflicts), v0.6
level 4 (facts per conflicted file, Git settings, updates, hub version), v0.7
level 5 (pause), v0.8 level 6 (explorer for earlier versions:
`/v1/explorer/states`, `browse`, `history`; restores that run in the daemon:
`/v1/restore/preview`, `start`, `job`, `cancel`), v0.8.1 level 7 (alarms with
`code` and `args`, which the GUI translates, see `model.AlarmCodes`;
`target_codes`; `software` when a pool is created). The GUI knows the minimum level it needs
and shows "blackup is older than this window" for an older daemon, instead
of individual errors. Every later API extension the GUI relies on raises the
level; endpoints are never silently redefined.

### Forwarder allow-list

The only way from the interface to the daemon is the Rust command
`api(method, path, body)`, which forwards to the socket and returns status,
JSON response and the note headers. It allows:

- only the methods `GET`, `POST`, `PUT`, `DELETE`;
- only paths with the prefix `/v1/`, without `..`, not `/v1/remote/serve`,
  `/v1/backup/init` (passphrase and paper key stay on the command line),
  `/v1/watch` (it has its own command), `/v1/restore` or `/v1/versions` (for the
  command line and windows before 0.8), at most 2048 bytes;
- a request body of at most 1 MiB, a daemon answer of at most 64 MiB (an
  error answer on `/v1/watch` is read up to 64 KiB);
- a timeout of 30 s; long requests (`POST /v1/restore/preview`, `POST
  /v1/explorer/states`, `POST /v1/backup/run`, `GET|POST
  /v1/backup/hub-settings`, `POST /v1/notify/test`) get 30 min.

The `watch` subscription and the other own commands (tray, notifications,
daemon start, settings, state, app info) are separate Tauri commands with
fixed arguments.

### Data flow: backup settings from a client (remote settings)

A client changes a pool's backup settings on the hub, never the other way
round and only if the hub allows it:

```
GUI "Hub & backup" / CLI (backup set <pool> --via-hub …)
  └─ client daemon: POST /v1/backup/hub-settings
       └─ ssh (forced command, as in §10) → hub: remote-serve
            └─ remote.Server: operation backup-set (backup-info is read-only and always allowed)
                 └─ guard rules: switch allow? member of the pool? only patch fields?
                    values within the lower/upper limits? → backup manager applies the patch
                      └─ notice via the configured channels + entry in backup log and hub log
```

`GET /v1/backup/hub-settings` takes the same route with the read-only
operation `backup-info`: for the pools the requesting device is a member of
it returns backup on/off, the last run (the pool's backup status as `backup
status` shows it, with the backup target replaced by `<backup target>`),
effective settings, the switch state and the lower limits. The hub switch
(`blackup backup remote-settings allow|deny|status`) exists only locally on
the hub (an SSH shell), is stored in `backup/remote-settings.json` and
defaults to `deny`; no `remote-serve` operation can reach it. With `deny`
the hub answers with the error code `remote_settings_denied`, an old hub
without the operation with `hub_unsupported`; the code crosses the SSH hop
as `error: [<code>] <message>`. A hub the client cannot reach, or whose
answer it cannot read, the client daemon reports itself as a conflict with
the code `hub_unreachable`. Rules and limits in detail:
[`backup.md`](backup.md) and [`hub.md`](hub.md) section 8.

### Security boundaries of the GUI

- No new network port. The socket stays accessible only to the own user;
  the GUI does not extend the attack surface beyond what the CLI can do.
- The forwarder allow-list above; `remote/serve` is unreachable from the GUI.
- Minimal Tauri permissions: no file system and no shell plugin for the
  interface; folder choice only through the dialog (folders only); starting
  the daemon is a fixed Rust command without arguments chosen by the UI (the
  program path comes from `gui.json`).
- Strict content security policy, no third-party content, external links
  only via the system browser.
- Invite codes never appear in logs or notifications; the clipboard is
  cleared after 60 s if it still holds the code.
- `backup init`, passphrase and paper key stay out of the GUI.
- Remote settings only with the hub switch and the guard rules; the default
  is `deny`.

## 12. Updates

Usage: [`operation.md`](operation.md) section 2.1. The daemon only *looks* for
a new release; replacing files is done by the process `blackup update`, which
the GUI starts as well. So the daemon never replaces itself, and an update goes
on when the daemon or the window ends.

```
daemon: update.Checker (once a day, on request) → api.github.com, latest release
          └─ state/update.json → GET /v1/update → notice in status, overview, one notification

blackup update
  lock → finish an update that was cut off → look for the release → ask
   → download → SHA256SUMS → run the new program once ("version")
   → keep the old files (update/previous) → look for the daemon again
   → replace, each file with one rename, the program last
   → restart → the new version answers? ── yes → done
                                         └─ no → old files and config.json back, old version runs
```

- **What is updated:** only what `install.sh` puts into `~/.local`, by the same
  rules (GUI only if installed, a masked unit stays masked, a stopped daemon
  stays stopped). A checkout build, a package, a development build or an older
  release is refused. So is an installation with the file `managed-by` next to
  `config.json`: `setup.sh` leaves it on the hub. It is no key in `config.json`,
  because older versions refuse unknown keys and could not run after a rollback.
- **The daemon** is found through its socket and must be the installed program.
  As a systemd unit it is restarted by systemd in one job, otherwise with its
  own environment and folder in a session of its own. Every process is
  identified by number and start time. If the daemon is a unit but systemd
  cannot be asked, nothing is changed.
- **Going back:** the new version has 60 s to answer, and 60 s more while it says
  that it waits for its Syncthing. A new daemon that does not end is killed. The
  old files are kept as hard links, so going back needs no disk space.
- **Cut off** (power loss, killed): `update/previous/update.json` exists from
  just before the first replaced file until the end. With it the next `blackup
  update` finishes the restart or goes back, and starts a daemon that was running.
- **One release back:** a new version must leave its data readable for the
  previous one. `make integration-prev` checks that with the real program of the
  previous release.
- **Hub:** clients see its version through the read-only `remote-serve` operation
  `info`; it is updated only with `setup.sh`.

Accepted limits: `SHA256SUMS` comes from the same place as the files, so it
finds damaged downloads, not a taken-over GitHub account (releases are not
signed). The daily check shows GitHub this device's IP address; it can be
switched off.

## 13. Pause

Usage: [`operation.md`](operation.md) section 6.

**State.** `pause.json` in the state folder (since, until, when the last one
ended), a file of its own because `config.json` rejects unknown keys and would
stop an older daemon. `POST /v1/pause` (body `{"until": …}`, empty: until
resumed) and `POST /v1/resume`; status and watch summary carry `paused`,
`paused_since`, `paused_until`, and while Syncthing has not followed yet
`pause_change` (`stopping`, `starting`, `failed`) with `pause_error`.

**Syncthing is stopped, not told to pause.** Pausing all folders and devices
inside a running Syncthing was measured first, with a prototype: it removed 56 %
of the CPU time and 29 % of the wake-ups of idling. Stopping the process, as
built, removes 98 % and 99 %: per 10 minutes 0.03 s of CPU time instead of 1.8 s,
and 0.6 wake-ups a second instead of 59, daemon and Syncthing together, with a
pool of 20,000 small files.

**Engine** (`internal/daemon/engine.go`). One goroutine brings Syncthing to what
the pause says now, so quick pauses and resumes cannot overlap. To stop, it
first blocks the shared client (every request, also those under way, fails with
the code `syncthing_not_ready`), then the supervisor ends the child; neither
counts as a restart. To start, it resumes the supervisor, waits for the API,
checks the device ID against the certificate and sets the options with a client
of its own, and only then unblocks the shared one. A start fails after 90 s
without an answer, after three exits, or on a wrong device ID (that process is
stopped); it is tried again every 30 s. The same 30 s check compares the wall
clock with the end, since a timer stands still while the machine sleeps.

**Who copes with it.**

- A daemon that starts paused takes its device ID from the certificate and
  serves the API without Syncthing.
- `pool.Manager.Tick` does nothing. Actions that need the others are refused
  before they start (`paused`, or `syncthing_not_ready` while it starts). A
  request caught in the middle is no failure.
- What is concluded from the others' silence (join probe, leaving, removal
  notice, empty new pool) starts over when Syncthing runs again.
- Ignores changed meanwhile are written to `.stignore` directly, and those of all
  pools once more before Syncthing starts, because it scans before the first
  tick.
- The conflict copies are not counted again (that walks every file); a daemon
  that starts paused counts them once.
- The event watchers end and start again with cursor 0 (the new process counts
  from 1). A crash or kill around a pause is a history gap, a planned stop is
  not.
- The backup scheduler starts no run; the notify service raises `pause:device`
  after 24 h, `pause:syncthing` when Syncthing is not back 10 minutes after the
  pause, and leaves "not seen" hints alone until 10 minutes after Syncthing runs
  again. Both alarms stay until Syncthing runs, and carry no reason, since they
  leave the device. A hub passes them to clients with texts of its own.
- A pause that began in the future (wrong clock) is moved to now and keeps its
  length.

Older versions ignore `pause.json` and sync; see
[`operation.md`, 6.6](operation.md#66-going-back-to-a-version-without-pause).

## Diagrams

The diagrams in `docs/diagrams/*.html` are self-contained HTML files (inline
CSS, no external resources, fixed width 1200 px). `scripts/render-diagrams.sh`
exports them as PNG with Playwright (the same files embedded above); commit
the HTML and the PNG together.

```bash
bash scripts/render-diagrams.sh
```
