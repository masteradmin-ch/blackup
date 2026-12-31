# Developing blackup

*Deutsch: [development.de.md](development.de.md)*

This page is for working on blackup itself: the toolchain, the make targets,
the test layers, CI and the release. How the code is built is described in
[architecture.md](architecture.md).

- [1. Toolchain](#1-toolchain)
- [2. Repository layout](#2-repository-layout)
- [3. Make targets](#3-make-targets)
- [4. Test layers](#4-test-layers)
- [5. Desktop end-to-end suite](#desktop-end-to-end-suite)
- [6. Before a merge](#6-before-a-merge)
- [7. CI](#7-ci)
- [8. Release](#8-release)
- [9. Documentation](#9-documentation)

## 1. Toolchain

| Tool | Needed for | Notes |
|---|---|---|
| Go 1.26 | everything | version from `go.mod`; `staticcheck` and `tygo` are Go tools in `go.mod` (`go tool …`), no separate install |
| Syncthing ≥ 2.0 in the `PATH` | `make integration`, `make gui-e2e` | the daemon refuses older major versions; CI uses v2.1.3. Tests that need it skip themselves without it |
| borg 1.4.x in the `PATH` | backup scenarios B1–B11 | they skip themselves without borg or with another version |
| shellcheck | `make lint` | optional locally (skipped with a note if missing), installed in CI |
| Python 3 with `venv` | `make test` (unittest), `make gui-desktop-e2e` | the desktop suite creates `.venv-desk/` itself |
| Node.js 24 + npm | all `gui-*` targets | `gui/package.json` requires `>=24`; `make gui-deps` runs `npm ci` when the lock file changed |
| Rust stable with `clippy` and `rustfmt` | `gui-lint`, `gui-test`, `gui-build`, `gui-e2e` | Tauri 2 shell in `gui/src-tauri` |
| Tauri system packages | building the GUI | see below |
| `tauri-driver` in `~/.cargo/bin`, `WebKitWebDriver`, `xvfb-run`, `dbus-run-session` | `make gui-e2e` | `cargo install tauri-driver --locked` |
| Podman with `podman-compose`, or Docker with its compose plugin | `make gui-desktop-e2e` | |
| `gh` (logged in) | AppImage from CI, releases | GitHub access |

Tauri system packages, as CI installs them (Ubuntu 24.04):

```bash
sudo apt-get install -y libwebkit2gtk-4.1-dev libappindicator3-dev librsvg2-dev patchelf libxdo-dev file
# for make gui-e2e additionally: webkit2gtk-driver xvfb
```

On Fedora (the development machines):

```bash
sudo dnf install -y webkit2gtk4.1-devel openssl-devel curl wget file \
  libappindicator-gtk3-devel librsvg2-devel libxdo-devel \
  webkitgtk6.0 xorg-x11-server-Xvfb
sudo dnf group install -y c-development
```

On Fedora `WebKitWebDriver` comes from `webkitgtk6.0`; it drives the app's
`webkit2gtk-4.1` WebView through `tauri-driver` without problems.

## 2. Repository layout

| Path | Content |
|---|---|
| `cmd/blackup`, `internal/` | the daemon and CLI (one Go binary); packages in [architecture.md §2](architecture.md#2-packages) |
| `gui/` | the GUI: `gui/src` (Svelte 5, TypeScript), `gui/src-tauri` (Rust), `gui/e2e` (WebDriver tests) |
| `gui/src/lib/gen/model.ts` | TypeScript types generated from `internal/model` (`make gen-ts`); never edit by hand |
| `test/integration/` | integration tests (build tag `integration`) |
| `test/desk/`, `scripts/e2e/desk/` | desktop end-to-end suite: pytest scenarios and the driver that runs inside the containers |
| `scripts/install.sh` | client install and update from a GitHub release |
| `scripts/hub/` | hub setup, join, remove, backup setup, restore access ([hub.md](hub.md)) |
| `scripts/e2e/emergency/` | emergency readiness tests on real machines (restore, network cut, standby, reboot, network switch); usage in the head of each script |
| `packaging/` | systemd user unit and `.desktop` entry templates |
| `docs/` | documentation; `docs/diagrams/` holds the diagram sources |
| `site/` | the documentation website, built from `docs/` ([§9](#the-website)) |

## 3. Make targets

| Target | What it does |
|---|---|
| `make build` | builds `bin/blackup`; the version comes from `git describe` (override with `VERSION=…`) |
| `make test` | Go unit tests with `-race`; shell tests (`scripts/hub/lib_test.sh`, `scripts/hub/create-service-user_test.sh`, `scripts/install_test.sh`, `scripts/check-doc-links_test.sh`); Python unittests in `scripts/e2e/desk` and `test/desk` |
| `make lint` | `gofmt`, `go vet` and `staticcheck` (also with the `integration` tag), `shellcheck` over all scripts if installed, then `make doc-links` |
| `make doc-links` | checks every relative link and anchor in `README*.md`, `docs/*.md` and `docs/guide/*.md` |
| `make integration` | integration tests with `-race`; `COUNT=n` repeats them, the timeout is 90 min per run (`TIMEOUT=` in minutes overrides it) |
| `make integration-prev` | starts the previous release on data this version wrote; required before a release (set `PREV_VERSION` and `PREV_SHA256` in the `Makefile` after each release) |
| `make check` | `lint test gui-lint gui-test integration` in a row |
| `make gen-ts` | regenerates `gui/src/lib/gen/model.ts` from `internal/model` (`tygo.yaml`) |
| `make check-gen` | fails if `model.ts` is stale or not committed |
| `make gui-deps` | `npm ci` in `gui/` when `package-lock.json` changed |
| `make gui-dist` | builds the frontend (`gui/dist`); every cargo target needs it |
| `make gui-lint` | `check-gen`, `svelte-check`, type check of `gui/e2e`, `cargo fmt --check`, `cargo clippy -D warnings` |
| `make gui-test` | vitest (`npm test`) and `cargo test` |
| `make gui-e2e` | builds `bin/blackup` and a debug app, then runs WebdriverIO against two test daemons under `xvfb-run` and `dbus-run-session` |
| `make gui-desktop-e2e` | the [desktop end-to-end suite](#desktop-end-to-end-suite) against an AppImage from CI |
| `make gui-build` | builds the AppImage to `bin/blackup-gui.AppImage`. **For local experiments only**: AppImages for testing or release always come from CI ([§8](#8-release)) |
| `make site` / `make site-dev` | tests and builds the [website](#the-website) into `site/dist`; shows it while you write |
| `make install` / `make uninstall` | installs or removes `~/.local/bin/blackup` and the systemd user unit (from source, daemon only) |

## 4. Test layers

| Layer | Command | Runs | Needs |
|---|---|---|---|
| Go unit tests | `make test` | `go test -race ./...` without build tag, seconds | Go |
| Shell tests | `make test` | the `*_test.sh` scripts against fakes | bash |
| Python unittests | `make test` | helpers of the desktop suite (`*_test.py`) | Python 3 |
| Integration | `make integration` | complete nodes (daemon + real Syncthing), minutes | Syncthing, borg for B1–B11 |
| GUI unit tests | `make gui-test` | vitest (Svelte components, stores, API layer) and `cargo test` (Rust shell) | Node, Rust |
| GUI WebDriver | `make gui-e2e` | a debug build of the app against two real daemons | `tauri-driver`, Xvfb, Syncthing |
| Desktop suite | `make gui-desktop-e2e` | the real AppImage on virtual desktops in containers, with a hub and network outages | Podman or Docker, CI AppImage |
| Emergency readiness | `scripts/e2e/emergency/*.sh` | production backup restore, real network cut, standby, reboot, WLAN/LTE switch | see the head of each script |

**Unit tests** need no Syncthing: `pool` depends only on the Syncthing
interface, so reconciler, join guard and use cases run against a fake;
`internal/borg` has an in-memory `borgfake` with real prune semantics. Tests of the
restore in place need files without a name (`O_TMPFILE`) and are skipped where
the temp folder has none, as on the overlay of a container; then set `TMPDIR` to a
folder on ext4, btrfs or tmpfs. With `BLACKUP_TEST_NEED_TMPFILE=1`, as in CI, they fail
instead of being skipped.

**Integration tests** (`test/integration/`) start complete nodes, each with its
own `BLACKUP_HOME` in temp folders. Every connection runs through a
controllable TCP proxy (`internal/testnet`) that can disconnect, restore, flap
and throttle, without root privileges.

| File | Scenarios |
|---|---|
| `join_test.go`, `join_edge_test.go`, `join_race_test.go`, `rejoin_test.go` | joining into an empty or filled folder, rejection, path protection, restart of the control folder, rejoin right after leaving |
| `membership_test.go` | remove, leave, concurrent actions, mutual removal |
| `crash_test.go` | daemon or Syncthing killed mid-sync, stale Syncthing, crash right after admission, vanished folder, empty mount point |
| `network_test.go` | offline drift, interrupted large transfer, flapping network |
| `topology_test.go` | chain topology, several pools, many files and Unicode names, distributed ignore lists |
| `hub_test.go`, `hub_insight_test.go` | **H1–H9**: a third node as hub with A↔B cut: store-and-forward, conflicts (up to two copies of the same losing version are possible), join while the creator is offline, hub found via its ledger address, hub outage, leave/removal carried by the hub, removing the hub, sync state, history/statistics/events |
| `backup_test.go`, `backup_guard_test.go`, `restore_test.go` | **B1–B11** with real borg against a local repository: first backup, change and restore, partial backup after the maximum interval, empty and shrink guards, interrupted run, retention, alarms, versions from all sources, in-place restore, restore through the hub |
| `explorer_test.go` | earlier versions: deleted files found and brought back, states of the pool, without the hub, ignored files, while paused, restore jobs, a copy next to the original, the daemon stopping in the middle |
| `pause_test.go` | pausing in both directions, history and conflicts afterwards, a restart while paused, running out in time, during a transfer, while joining or leaving, reading and restoring while paused |
| `update_test.go` | `blackup update`: installing and restarting, going back when the new daemon exits, stays silent or changed the configuration |
| `join_status_test.go` | a new member does not count as in sync before the list of files is here; an empty pool |
| `conflict_resolve_test.go` | which device a conflict names, keeping the version in use, taking the other one, a file that changes meanwhile, kept copies survive the cleanup |
| `ignored_test.go` | ignored files in a folder that is deleted, renamed or moved on another device: moved aside, also while a program writes, after a pause, with an exception in the list; Syncthing's cleanup leaves them alone; together with the release before (`make integration-prev`) |
| `prev_test.go` (`make integration-prev`) | together with the release before: new client and old hub, old client and new hub, going back and returning |
| `watch_test.go` | **W1–W2**: the watch stream pushes changes, ends on shutdown and gets a new `boot` |
| `remotesettings_test.go` | **R1–R2**: remote backup settings denied, allowed within limits |

**GUI WebDriver tests** (`gui/e2e/specs/stage1.e2e.ts`, `stage2.e2e.ts`,
`stage3-conflicts.e2e.ts`, `stage4-pause.e2e.ts`, `stage5-explorer.e2e.ts`,
`stage6-explorer-window.e2e.ts`, `stage7-layout.e2e.ts`, `stage8-messages.e2e.ts`)
start two test daemons on free loopback ports (never 22000) under one temp
root, which is removed at the end, and drive the debug app through
`tauri-driver`: overview, creating and joining a pool with push updates,
"blackup is not running" and "Start blackup", ignore list, restoring a version,
changing when something is reported, a hub that cannot be reached, links of older versions
that now lead to a section of the settings, switching the language and the theme, keeping the one in use for three files at once,
using the other version of one after looking at the differences, pausing and resuming, finding and bringing back earlier
versions with a hub, and the same tab by keyboard, with long lists, without the hub and
with an older daemon, that the tabs of a pool stay in their place when it opens and texts break
between words, the message about ignored files that were kept, and a new pool with and
without the checkbox for software projects.

## Desktop end-to-end suite

`make gui-desktop-e2e` runs the packaged AppImage on a virtual desktop (Xvfb,
session bus, AT-SPI, a replacement tray watcher) in Podman or Docker
containers, against real daemons, a real hub with real borg and real network
outages. It covers what `make gui-e2e` (WebDriver on a debug build) cannot
see: the tray, the window life cycle, processes, the AppImage itself and the
network between devices.

**When to run it:** before merging changes to `gui/`, `internal/model`,
`internal/api` or the watch stream, and before every release, always with both
distribution runs. Never run two invocations
at the same time on one container engine: `run.sh` removes all `desk-*`
containers and networks at the start and at the end.

**AppImage:** the suite never builds one. Take it from CI, built from the
commit under test: without `--ref` CI builds the default branch, and the
`appimage` artifact does not say which commit it came from (neither does
`bin/blackup-gui.AppImage`, which `make gui-build` also writes):

```bash
gh workflow run gui.yml --ref <branch> -f appimage=true
gh run download <run-id> -n appimage -D bin/
mv bin/blackup*.AppImage bin/blackup-gui.AppImage
```

Each run records the AppImage's sha256 and modification time with
`git rev-parse HEAD` in `out/desk-e2e/<run>/appimage.txt` and warns (without
failing) when the AppImage is older than the last commit touching `gui/`.

**Prerequisites:** Podman with `podman-compose`, or Docker with its compose
plugin; Go and Python 3 (with `venv`) on the host.

**Run it:**

```bash
make gui-desktop-e2e                                  # both distribution runs, once
DESK_DISTROS=debian K=test_stage1 COUNT=3 make gui-desktop-e2e
```

| Variable | Default | Meaning |
|---|---|---|
| `APPIMAGE` | `bin/blackup-gui.AppImage` | AppImage to test; the run fails with a clear message if it is missing |
| `DESK_DISTROS` | `fedora debian` | distribution runs: `fedora` (GUI on Fedora 44, all scenarios) and `debian` (GUI on Debian 13, the distro-sensitive subset); the peer runs the other distribution, the hub is always Debian |
| `COUNT` | `1` | repeat everything n times |
| `K` | empty | pytest `-k` expression to select tests |
| `DESK_ENGINE` | `podman`, else `docker` | container engine |
| `DESK_NET_MODE` | `disconnect` | how a device vanishes in the outage scenarios: `disconnect` (engine network disconnect), `link` (`ip link` down inside the container) or `drop` (nftables drop). The silent hub outage always uses `drop` |
| `DESK_RUN_LIMIT_S` | `2400` | time limit in seconds per distribution run |

The target builds a static `blackup` and the two images (cached after the
first run), creates `.venv-desk/` (git-ignored) and runs pytest on the host,
one compose project per test module and distribution run. The targets are
about 20 minutes for the Fedora run and 8 minutes for the Debian run, so
about 25 to 30 minutes for the mandatory pass; the last measured run took
about 13 minutes for Fedora and 8 for Debian (images cached). Each test
has a limit of 600 seconds.

**Scenarios.** The devices are `gui` (the AppImage under test), `peer`
(a second desktop) and `hub` (daemon, sshd and borg, no desktop). Scenarios
marked "Fedora" run only in the Fedora run; all others run in both.

| Test | Checks |
|---|---|
| `test_stage1.py::test_01` | the GUI starts, the tray says "Everything is fine", the window shows the empty overview |
| `test_stage1.py::test_02` | daemon stopped from the CLI: tray "Not running" within 3 s, last known pools as "Unknown", the overview with a translated reason |
| `test_stage1.py::test_03` | "Start blackup" from the tray (direct spawn, no systemd); the daemon survives quitting the GUI |
| `test_stage1.py::test_04` | create a pool in the window, copy the invite code |
| `test_stage1.py::test_05` | join in the GUI on `peer` while both devices are already connected; each shows the other's name |
| `test_stage1.py::test_06` | closing the window keeps the process and the tray; "Open blackup" opens the overview |
| `test_stage1.py::test_07` | switch to German, tray and "blackup is not running" in German, back to the system language |
| `test_stage1.py::test_08` | the clipboard is cleared 60 s after copying the code |
| `test_stage1.py::test_09` | a conflict copy from concurrent edits (daemon on `peer` stopped meanwhile) turns the tray to "One thing needs you"; "Keep the one in use for all" and confirming in the window turn it back to "Everything is fine" within 15 s, and the copy is gone on `peer` too |
| `test_stage1.py::test_10` | ignored files that were kept: "Open folder" starts `xdg-open` (a stand-in) with exactly their folder and without the variables of the AppImage; if it fails, the window says so |
| `test_hub_network.py::test_00` | fixture: pool on `gui`, `peer` and `hub`, hub backup with one archive, a local version on `gui` |
| `test_hub_network.py::test_01` | set up the hub on the page "Hub & backup", copy the `authorized_keys` line; hub versions become visible |
| `test_hub_network.py::test_02` | versions from this device, the hub and the backup; restore into a folder chosen in the GTK file dialog |
| `test_hub_network.py::test_03` (Fedora) | the seven statistics bars carry an accessible text |
| `test_hub_network.py::test_04` (Fedora) | remote settings with `deny`: the hub form is read-only |
| `test_hub_network.py::test_05` (Fedora) | remote settings with `allow`: one save is applied on the hub and logged once in its backup log |
| `test_hub_network.py::test_06` (Fedora) | a failed hub backup is on the overview and turns the tray to "One thing needs you" after a restart of the GUI; its alarm shows as one short line, is notified once, leads to "Hub & backup", can be acknowledged and resolves when the hub's backup works again |
| `test_hub_network.py::test_07` (Fedora) | `peer` goes offline while both change files: the member list shows it, afterwards the files converge with one conflict copy and one notification |
| `test_hub_network.py::test_08` (Fedora) | silent hub outage (packets dropped): "Earlier versions" shows the notice with the date of its list, the version on the hub is off with the reason, the one on this device is not; "Hub & backup" says that the hub is gone instead of hanging; afterwards the version on the hub can be had again |
| `test_explorer.py::test_01` | a file deleted on `peer` is listed as "Deleted" with the time; "Bring back" asks, then the file is back on all devices with its content and time |
| `test_explorer.py::test_02` | the state of the backup shows a folder as it was; "Reset folder" names the right numbers, puts the contents back on all devices, leaves the new file and keeps what it replaced |
| `test_explorer.py::test_03` | "Copy next to it": the file with the version's time in its name is in the list at once and on all devices, the original is unchanged |
| `test_explorer.py::test_04` | the search finds a deleted file in another folder |
| `test_explorer.py::test_05` | hub gone: the notice with the date of the list, browsing goes on, what is on this device can be reset, the rest is off with the reason; afterwards all of it works again |
| `test_explorer.py::test_06` | all rows of a folder with 500 files are in the accessibility tree, and the last one opens |
| `test_pause.py::test_01` | fixture: files go both ways between `gui` and `peer`; the tray offers the three pauses |
| `test_pause.py::test_02` | "Until I resume" from the tray: "Paused until you resume" in tray and window, and for 15 s a new file goes neither way |
| `test_pause.py::test_03` | creating a pool while paused is refused with a sentence and "Resume" |
| `test_pause.py::test_04` | "Resume" from the tray: the files arrive, "Everything is fine", no conflict copy |
| `test_update.py::test_01` | a new version is offered once |
| `test_update.py::test_02` | "Update now" replaces daemon and GUI |
| `test_update.py::test_03` | a broken new version goes back to the old one |

**Results and artifacts** land in `out/desk-e2e/<run>/<n>/<distro>/`, where
`<run>` is the UTC start time and `<n>` the repetition. Each distribution run
leaves `junit.xml` there. On success that is all. A failing test adds a folder
`<test>/` with, per desktop device (`gui`, `peer`), the AT-SPI tree
(`<role>-tree.txt`) and the tray menu (`<role>-tray.json`); per device (`gui`,
`peer`, `hub`) a copy of `~/.desk` in `<role>-desk/` (its logs; on the
desktop devices the daemon, GUI and notification logs and the screenshot
`shot.png`) and
the log of a GUI-started daemon (`<role>-gui-started-daemon.log`); from the hub
also the backup log of every pool (`hub-backup-log.txt`) and its sshd log
(`hub-sshd.log`). A part that could not be collected is replaced by a
`*.error` file. If the containers do not even come up, the same files land in
`setup-<project>/`.

**Limits:** Xvfb without a window manager or panel, not the real KDE desktop
(window icon, menu launch, autostart after login stay a short manual check
before a release); the containers have no systemd, so only the direct-spawn
path of a GUI-started daemon is covered, not `systemd-run --user --scope`;
mail and ntfy delivery are not covered (integration test `TestB8`, `internal/notify`
tests, Phase 3 E2E); no Windows or macOS.

## 6. Before a merge

Every change goes through its own branch and pull request; `main` stays
green. Before merging, locally:

| Change | Gate |
|---|---|
| documentation only | `make doc-links`, and `make site` with the films |
| `site/` | `make site` with the films |
| Go code or scripts | `make lint test`, then `make integration` (or `make check` for everything) |
| `gui/` | `make gui-lint gui-test`, plus `make gui-e2e` for changed flows |
| `gui/`, `internal/model`, `internal/api` or the watch stream | additionally `make gui-desktop-e2e` with both distribution runs, on a CI AppImage of the commit under test |
| `internal/model` | `make gen-ts` and commit `gui/src/lib/gen/model.ts` (`make check-gen` fails otherwise) |

Tests that need a real Syncthing check `exec.LookPath("syncthing")` and skip
themselves otherwise; a green run without Syncthing in the `PATH` therefore
proves little. Run `make integration` on a machine that has it.

## 7. CI

GitHub Actions is kept small on purpose. The integration tests run locally.

| Workflow | Trigger | Does |
|---|---|---|
| `.github/workflows/ci.yml` | pull requests to `main`, except changes only to `*.md`, `docs/**`, `gui/**` or `site/**`; manual start | `make lint`, `make test`; the job `integration` (`make integration` with Syncthing v2.1.3) runs only on manual start (`workflow_dispatch`) |
| `.github/workflows/gui.yml` | pull requests touching `gui/**`, `internal/model/**`, `tygo.yaml`, `Makefile` or the workflow itself; manual start | `make gui-lint`, `make gui-test` on ubuntu-24.04; with `-f appimage=true` also `make gui-build` and the artifact `appimage` (kept 7 days) |
| `.github/workflows/release.yml` | push of a tag `v*` | builds the daemon (`CGO_ENABLED=0`) and the AppImage on ubuntu-24.04 and publishes the GitHub release |
| `.github/workflows/site.yml` | push to `main` and pull requests to `main` touching `docs/**`, `site/**` or the workflow itself; manual start | `make site` with the films of the branch `site-films`; on `main` publishes the result with GitHub Pages |

```bash
gh workflow run ci.yml --ref <branch>                     # lint, unit and integration on demand
gh workflow run gui.yml --ref <branch> -f appimage=true   # AppImage of <branch>
```

**AppImages are built only in CI.** The runner is ubuntu-24.04 (glibc 2.39),
so the AppImage also starts on Debian 13 (glibc 2.41) and Fedora 44. An
AppImage built on a development machine with a newer glibc would not start on
older systems. `make gui-build` stays for local experiments; never test or
ship its output.

## 8. Release

A release is a tag `v<major>.<minor>.<patch>` on `main`. The release workflow
builds and publishes; nothing is uploaded by hand.

1. **Gates on the release commit** (on top of the per-merge gates above):
   - `make lint test gui-lint gui-test`
   - `make gui-e2e`
   - `COUNT=5 make integration`
   - `make integration-prev`
   - `make gui-desktop-e2e` with both distribution runs, on a CI AppImage
     built from this commit
   - the short manual check on a real KDE desktop: window icon, launch from
     the menu, autostart after login (Xvfb cannot show these)
2. **Version bump pull request:** set the version in `gui/package.json`,
   `gui/src-tauri/tauri.conf.json` and `gui/src-tauri/Cargo.toml`, then
   refresh the lock files (`cd gui && npm install --package-lock-only`;
   `cargo update -p blackup-gui --manifest-path gui/src-tauri/Cargo.toml`).
   The daemon needs no bump: its version is the tag (`git describe`).
   (The release workflow also writes the tag into `tauri.conf.json`, so the
   AppImage always carries the tag's version.)
3. **Tag and push:**

   ```bash
   git switch main && git pull --ff-only
   git tag -a vX.Y.Z -m "blackup X.Y.Z: <summary>"
   git push origin vX.Y.Z
   gh run watch --exit-status $(gh run list --workflow release.yml --limit 1 --json databaseId -q '.[0].databaseId')
   ```

4. **Check the assets:**

   ```bash
   d=$(mktemp -d) && cd "$d"
   gh release download vX.Y.Z --repo masteradmin-ch/blackup
   sha256sum -c SHA256SUMS
   ./blackup-linux-amd64 version
   ```

   The release holds `blackup-linux-amd64` (+ `.sha256`),
   `blackup-gui-linux-amd64.AppImage`, `blackup.service.in`,
   `blackup-gui.desktop.in`, `blackup-gui.png` and `SHA256SUMS`, which is
   what `scripts/install.sh` downloads and verifies.
5. **Roll out:** the hub first, with `scripts/hub/setup.sh` from a checkout of
   the new tag (it builds from the working tree; see [hub.md](hub.md)), then
   the clients one by one with `scripts/install.sh --version vX.Y.Z`. Check
   after each device that every member is still `UP-TO-DATE`.

## 9. Documentation

- English is the primary language. Every page has a German twin `*.de.md`
  with the same structure, updated in the same pull request (Swiss spelling:
  "ss", no "ß").
- `make doc-links` (part of `make lint`) checks every relative link and
  anchor. When you rename a heading that other pages link to, keep the old
  anchor with an explicit `<a id="…"></a>`.
- Examples use placeholders, never real addresses, passwords or tokens.
- Diagrams: edit the self-contained HTML in `docs/diagrams/` (inline CSS,
  fixed width 1200 px), then render the PNGs with
  `bash scripts/render-diagrams.sh` (Node.js; Playwright downloads Chromium
  once) and commit both.
- The docs describe the current state and must stand on their own.

### The website

The website is built from the same files: `site/` (Astro with Starlight, its
own `package.json`) holds only the look, the navigation and the home page.

- A guide page is `docs/guide/<slug>.md` with its twin `<slug>.de.md`. The
  slugs are listed in [site/SLUGS.md](../site/SLUGS.md); a new page is entered
  in `site/pages.mjs`, then run `npm run slugs` in `site/`.
- A film is a link alone on its line:
  `[Film: Pause for an hour](https://blackup.app/films/en/pause.mp4)`.
  The build turns it into a video with the text as its caption.
- The build fails on a broken link, a missing anchor or picture, a page that
  is not in the navigation, a missing film, and anything loaded from another
  server. Planned pages that do not exist yet are listed and left out.
- The home page takes the version from `gui/package.json` and the install
  command from `docs/guide/install.md`. The picture that chats show next to a
  link is `site/social/preview.html`, rendered with
  `bash site/social/render.sh`; commit both.

```bash
make site-dev                             # look at it while writing; missing films and pages are allowed
SITE_FILMS=/path/to/films make site       # as in CI
cd site && npm run preview                # the finished site, with search
```

| Variable | Meaning |
|---|---|
| `SITE_URL`, `SITE_BASE` | address and path the site will lie under; default `https://blackup.app` and `/` |
| `SITE_FILMS` | folder with `en/<name>.mp4`, `en/<name>.jpg` (the still picture) and the same in `de/`; default `site/films` |
| `SITE_ALLOW_MISSING_FILMS=1`, `SITE_ALLOW_MISSING_PAGES=1` | show a placeholder, or plain text in place of a link, instead of failing |

The films are not on `main`. They lie on the branch `site-films`, which has a
single commit that is replaced each time, so that old films do not stay in
the history:

```bash
d=$(mktemp -d) && cp -r /path/to/films/. "$d" && cd "$d"
git init -qb site-films && git add . && git commit -qm "Films"
git push --force git@github.com:masteradmin-ch/blackup.git site-films
gh workflow run site.yml --repo masteradmin-ch/blackup   # new films do not start it
```

The workflow `site.yml` publishes every change on `main` with GitHub Pages
(repository settings, Pages, source "GitHub Actions") and asks Pages for the
address, so a changed domain needs only a new run.
