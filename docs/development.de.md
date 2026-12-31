# An blackup entwickeln

> **Hinweis:** Dies ist die deutsche Übersetzung von [development.md](development.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

Diese Seite ist für die Arbeit an blackup selbst: Werkzeuge, Make-Targets,
Testebenen, CI und Release. Wie der Code aufgebaut ist, beschreibt
[architecture.de.md](architecture.de.md).

- [1. Werkzeuge](#1-werkzeuge)
- [2. Aufbau des Repositorys](#2-aufbau-des-repositorys)
- [3. Make-Targets](#3-make-targets)
- [4. Testebenen](#4-testebenen)
- [5. Desktop-Ende-zu-Ende-Suite](#desktop-ende-zu-ende-suite)
- [6. Vor einem Merge](#6-vor-einem-merge)
- [7. CI](#7-ci)
- [8. Release](#8-release)
- [9. Dokumentation](#9-dokumentation)

## 1. Werkzeuge

| Werkzeug | Gebraucht für | Hinweise |
|---|---|---|
| Go 1.26 | alles | Version aus `go.mod`; `staticcheck` und `tygo` sind Go-Tools in `go.mod` (`go tool …`), keine eigene Installation |
| Syncthing ≥ 2.0 im `PATH` | `make integration`, `make gui-e2e` | der Daemon lehnt ältere Hauptversionen ab; die CI nutzt v2.1.3. Tests, die es brauchen, überspringen sich ohne |
| borg 1.4.x im `PATH` | Sicherungsszenarien B1–B11 | sie überspringen sich ohne borg oder mit einer anderen Version |
| shellcheck | `make lint` | lokal optional (fehlt es, wird mit Hinweis übersprungen), in der CI installiert |
| Python 3 mit `venv` | `make test` (unittest), `make gui-desktop-e2e` | die Desktop-Suite legt `.venv-desk/` selbst an |
| Node.js 24 + npm | alle `gui-*`-Targets | `gui/package.json` verlangt `>=24`; `make gui-deps` führt `npm ci` aus, wenn sich die Lock-Datei geändert hat |
| Rust stable mit `clippy` und `rustfmt` | `gui-lint`, `gui-test`, `gui-build`, `gui-e2e` | Tauri-2-Shell in `gui/src-tauri` |
| Tauri-Systempakete | GUI bauen | siehe unten |
| `tauri-driver` in `~/.cargo/bin`, `WebKitWebDriver`, `xvfb-run`, `dbus-run-session` | `make gui-e2e` | `cargo install tauri-driver --locked` |
| Podman mit `podman-compose` oder Docker mit seinem Compose-Plugin | `make gui-desktop-e2e` | |
| `gh` (angemeldet) | AppImage aus der CI, Releases | Zugriff auf GitHub |

Tauri-Systempakete, wie die CI sie installiert (Ubuntu 24.04):

```bash
sudo apt-get install -y libwebkit2gtk-4.1-dev libappindicator3-dev librsvg2-dev patchelf libxdo-dev file
# für make gui-e2e zusätzlich: webkit2gtk-driver xvfb
```

Auf Fedora (den Entwicklungsrechnern):

```bash
sudo dnf install -y webkit2gtk4.1-devel openssl-devel curl wget file \
  libappindicator-gtk3-devel librsvg2-devel libxdo-devel \
  webkitgtk6.0 xorg-x11-server-Xvfb
sudo dnf group install -y c-development
```

Auf Fedora kommt `WebKitWebDriver` aus `webkitgtk6.0`; es steuert die
`webkit2gtk-4.1`-WebView der App über `tauri-driver` ohne Probleme.

## 2. Aufbau des Repositorys

| Pfad | Inhalt |
|---|---|
| `cmd/blackup`, `internal/` | Daemon und CLI (ein Go-Binary); Pakete in [architecture.de.md §2](architecture.de.md#2-pakete) |
| `gui/` | die GUI: `gui/src` (Svelte 5, TypeScript), `gui/src-tauri` (Rust), `gui/e2e` (WebDriver-Tests) |
| `gui/src/lib/gen/model.ts` | aus `internal/model` erzeugte TypeScript-Typen (`make gen-ts`); nie von Hand ändern |
| `test/integration/` | Integrationstests (Build-Tag `integration`) |
| `test/desk/`, `scripts/e2e/desk/` | Desktop-Ende-zu-Ende-Suite: pytest-Szenarien und der Treiber, der in den Containern läuft |
| `scripts/install.sh` | Client-Installation und -Update aus einem GitHub-Release |
| `scripts/hub/` | Hub einrichten, beitreten, entfernen, Sicherung einrichten, Restore-Zugriff ([hub.de.md](hub.de.md)) |
| `scripts/e2e/emergency/` | Ernstfall-Tests auf echten Rechnern (Restore, Netztrennung, Standby, Neustart, Netzwechsel); Aufruf im Kopf jedes Skripts |
| `packaging/` | Vorlagen für die systemd-User-Unit und den `.desktop`-Eintrag |
| `docs/` | Dokumentation; `docs/diagrams/` enthält die Quellen der Diagramme |
| `site/` | die Doku-Website, gebaut aus `docs/` ([§9](#die-website)) |

## 3. Make-Targets

| Target | Was es tut |
|---|---|
| `make build` | baut `bin/blackup`; die Version kommt aus `git describe` (überschreibbar mit `VERSION=…`) |
| `make test` | Go-Unit-Tests mit `-race`; Shell-Tests (`scripts/hub/lib_test.sh`, `scripts/hub/create-service-user_test.sh`, `scripts/install_test.sh`, `scripts/check-doc-links_test.sh`); Python-Unittests in `scripts/e2e/desk` und `test/desk` |
| `make lint` | `gofmt`, `go vet` und `staticcheck` (auch mit dem Tag `integration`), `shellcheck` über alle Skripte, falls installiert, danach `make doc-links` |
| `make doc-links` | prüft jeden relativen Link und Anker in `README*.md`, `docs/*.md` und `docs/guide/*.md` |
| `make integration` | Integrationstests mit `-race`; `COUNT=n` wiederholt sie, das Zeitlimit ist 90 min pro Durchlauf (`TIMEOUT=` in Minuten überschreibt es) |
| `make integration-prev` | startet das vorige Release auf Daten dieser Version; Pflicht vor einem Release (`PREV_VERSION` und `PREV_SHA256` im `Makefile` nach jedem Release nachziehen) |
| `make check` | `lint test gui-lint gui-test integration` nacheinander |
| `make gen-ts` | erzeugt `gui/src/lib/gen/model.ts` neu aus `internal/model` (`tygo.yaml`) |
| `make check-gen` | schlägt fehl, wenn `model.ts` veraltet oder nicht committet ist |
| `make gui-deps` | `npm ci` in `gui/`, wenn sich `package-lock.json` geändert hat |
| `make gui-dist` | baut das Frontend (`gui/dist`); jedes cargo-Target braucht es |
| `make gui-lint` | `check-gen`, `svelte-check`, Typprüfung von `gui/e2e`, `cargo fmt --check`, `cargo clippy -D warnings` |
| `make gui-test` | vitest (`npm test`) und `cargo test` |
| `make gui-e2e` | baut `bin/blackup` und eine Debug-App und startet dann WebdriverIO gegen zwei Test-Daemons unter `xvfb-run` und `dbus-run-session` |
| `make gui-desktop-e2e` | die [Desktop-Ende-zu-Ende-Suite](#desktop-ende-zu-ende-suite) gegen ein AppImage aus der CI |
| `make gui-build` | baut das AppImage nach `bin/blackup-gui.AppImage`. **Nur für lokale Versuche**: AppImages für Tests oder Releases kommen immer aus der CI ([§8](#8-release)) |
| `make site` / `make site-dev` | testet und baut die [Website](#die-website) nach `site/dist`; zeigt sie, während du schreibst |
| `make install` / `make uninstall` | installiert oder entfernt `~/.local/bin/blackup` und die systemd-User-Unit (aus dem Quellcode, nur Daemon) |

## 4. Testebenen

| Ebene | Befehl | Läuft | Braucht |
|---|---|---|---|
| Go-Unit-Tests | `make test` | `go test -race ./...` ohne Build-Tag, Sekunden | Go |
| Shell-Tests | `make test` | die `*_test.sh`-Skripte gegen Fakes | bash |
| Python-Unittests | `make test` | Hilfsmodule der Desktop-Suite (`*_test.py`) | Python 3 |
| Integration | `make integration` | vollständige Knoten (Daemon + echtes Syncthing), Minuten | Syncthing, borg für B1–B11 |
| GUI-Unit-Tests | `make gui-test` | vitest (Svelte-Komponenten, Stores, API-Schicht) und `cargo test` (Rust-Shell) | Node, Rust |
| GUI-WebDriver | `make gui-e2e` | ein Debug-Build der App gegen zwei echte Daemons | `tauri-driver`, Xvfb, Syncthing |
| Desktop-Suite | `make gui-desktop-e2e` | das echte AppImage auf virtuellen Desktops in Containern, mit Hub und Netzausfällen | Podman oder Docker, AppImage aus der CI |
| Ernstfall-Tauglichkeit | `scripts/e2e/emergency/*.sh` | Restore aus der produktiven Sicherung, echte Netztrennung, Standby, Neustart, WLAN/LTE-Wechsel | siehe Kopf der Skripte |

**Unit-Tests** brauchen kein Syncthing: `pool` hängt nur vom
Syncthing-Interface ab, darum laufen Reconciler, Beitrittswächter und
Anwendungsfälle gegen einen Fake; `internal/borg` hat ein `borgfake` im
Speicher mit echter Prune-Semantik. Tests der Wiederherstellung an Ort und Stelle
brauchen Dateien ohne Namen (`O_TMPFILE`) und werden übersprungen, wo der
Temp-Ordner keine kann, etwa auf dem Overlay eines Containers; setze `TMPDIR` dann
auf einen Ordner auf ext4, btrfs oder tmpfs. Mit `BLACKUP_TEST_NEED_TMPFILE=1`,
wie in der CI, schlagen sie fehl, statt übersprungen zu werden.

**Integrationstests** (`test/integration/`) starten vollständige Knoten, jeden
mit eigenem `BLACKUP_HOME` in Temp-Ordnern. Jede Verbindung läuft über einen
steuerbaren TCP-Proxy (`internal/testnet`), der trennen, wiederherstellen,
flattern und drosseln kann, ohne root-Rechte.

| Datei | Szenarien |
|---|---|
| `join_test.go`, `join_edge_test.go`, `join_race_test.go`, `rejoin_test.go` | Beitritt in einen leeren oder gefüllten Ordner, Ablehnung, Pfadschutz, Neustart des Steuerordners, erneuter Beitritt direkt nach dem Austreten |
| `membership_test.go` | Entfernen, Austreten, gleichzeitige Aktionen, gegenseitiges Entfernen |
| `crash_test.go` | Daemon oder Syncthing mitten im Sync beendet, liegengebliebenes Syncthing, Absturz direkt nach der Aufnahme, verschwundener Ordner, leerer Mountpoint |
| `network_test.go` | Offline-Drift, unterbrochene grosse Übertragung, flatterndes Netz |
| `topology_test.go` | Kettentopologie, mehrere Pools, viele Dateien und Unicode-Namen, verteilte Ausschlusslisten |
| `hub_test.go`, `hub_insight_test.go` | **H1–H9**: ein dritter Knoten als Hub, A↔B getrennt: Store-and-Forward, Konflikte (bis zu zwei Kopien derselben unterlegenen Version möglich), Beitritt bei offline Ersteller, Hub über seine Ledger-Adresse gefunden, Hub-Ausfall, Austreten/Entfernen über den Hub, Hub entfernen, Sync-Stand, Verlauf/Statistik/Ereignisse |
| `backup_test.go`, `backup_guard_test.go`, `restore_test.go` | **B1–B11** mit echtem borg gegen ein lokales Repository: erste Sicherung, Änderung und Wiederherstellung, Teilsicherung nach dem Höchstabstand, Leer- und Schrumpfwächter, unterbrochener Lauf, Aufbewahrung, Alarme, Versionen aus allen Quellen, Wiederherstellen an Ort und Stelle, Wiederherstellen über den Hub |
| `explorer_test.go` | frühere Versionen: Gelöschtes finden und zurückholen, Stände des Pools, ohne den Hub, ignorierte Dateien, während einer Pause, Wiederherstellungs-Jobs, eine Kopie daneben, der Daemon endet mittendrin |
| `pause_test.go` | Pause in beide Richtungen, Verlauf und Konflikte danach, Neustart während der Pause, Ablauf nach Zeit, während einer Übertragung, beim Beitreten oder Austreten, Lesen und Wiederherstellen während der Pause |
| `update_test.go` | `blackup update`: installieren und neu starten, zurückgehen, wenn der neue Daemon endet, stumm bleibt oder die Konfiguration geändert hat |
| `join_status_test.go` | ein neues Mitglied gilt nicht als synchron, bevor die Dateiliste da ist; ein leerer Pool |
| `conflict_resolve_test.go` | welches Gerät ein Konflikt nennt, die geltende Version behalten, die andere nehmen, eine Datei ändert sich inzwischen, behaltene Kopien überstehen das Aufräumen |
| `ignored_test.go` | ignorierte Dateien in einem Ordner, der auf einem anderen Gerät gelöscht, umbenannt oder verschoben wird: beiseitegelegt, auch während ein Programm schreibt, nach einer Pause, mit einer Ausnahme in der Liste; Syncthings Aufräumen lässt sie in Ruhe; zusammen mit dem Release davor (`make integration-prev`) |
| `prev_test.go` (`make integration-prev`) | zusammen mit dem Release davor: neuer Client und alter Hub, alter Client und neuer Hub, zurückgehen und wiederkommen |
| `watch_test.go` | **W1–W2**: der Watch-Stream schickt Änderungen, endet beim Herunterfahren und bekommt ein neues `boot` |
| `remotesettings_test.go` | **R1–R2**: Remote-Einstellungen für die Sicherung abgelehnt bzw. innerhalb der Grenzen erlaubt |

**GUI-WebDriver-Tests** (`gui/e2e/specs/stage1.e2e.ts`, `stage2.e2e.ts`,
`stage3-conflicts.e2e.ts`, `stage4-pause.e2e.ts`, `stage5-explorer.e2e.ts`,
`stage6-explorer-window.e2e.ts`, `stage7-layout.e2e.ts`, `stage8-messages.e2e.ts`)
starten zwei Test-Daemons auf freien Loopback-Ports (nie 22000) unter einem
gemeinsamen Temp-Ordner, der am Ende gelöscht wird, und steuern die Debug-App
über `tauri-driver`: Übersicht, Pool erstellen und beitreten mit
Push-Aktualisierung, "blackup läuft nicht" und "blackup starten",
Ausschlussliste, eine Version wiederherstellen, ändern, wann etwas gemeldet wird, ein
Hub, der nicht erreichbar ist, Links älterer Versionen, die jetzt zu einem Abschnitt der
Einstellungen führen, Sprache und Farbschema wechseln, bei drei
Dateien auf einmal die gültige Version behalten, bei einer nach einem
Blick auf die Unterschiede die andere verwenden, pausieren und fortsetzen, frühere
Versionen mit einem Hub finden und zurückholen, dasselbe mit der Tastatur, mit langen
Listen, ohne den Hub und mit einem älteren Daemon, dass die Tabs eines Pools beim
Öffnen an ihrem Platz bleiben und Texte zwischen Wörtern umbrechen, die Meldung über
aufbewahrte ignorierte Dateien, und ein neuer Pool mit und ohne das Häkchen für
Softwareprojekte.

## Desktop-Ende-zu-Ende-Suite

`make gui-desktop-e2e` startet das gepackte AppImage auf einem virtuellen
Desktop (Xvfb, Session-Bus, AT-SPI, ein Ersatz-Tray-Watcher) in Podman- oder
Docker-Containern, gegen echte Daemons, einen echten Hub mit echtem borg und
echte Netzausfälle. Sie deckt ab, was `make gui-e2e` (WebDriver auf einem
Debug-Build) nicht sieht: Tray, Fensterlebenszyklus, Prozesse, das AppImage
selbst und das Netz zwischen den Geräten.

**Wann sie läuft:** vor dem Merge von Änderungen an `gui/`, `internal/model`,
`internal/api` oder am Watch-Stream und vor jedem Release, immer mit beiden
Distributionsläufen. Nie zwei Aufrufe
gleichzeitig auf einer Container-Engine: `run.sh` entfernt am Anfang und am
Ende alle `desk-*`-Container und -Netze.

**AppImage:** die Suite baut keines. Es kommt aus der CI, gebaut aus dem
Commit, der getestet wird: ohne `--ref` baut die CI den Standard-Branch, und
das Artefakt `appimage` sagt nicht, aus welchem Commit es stammt (ebenso wenig
`bin/blackup-gui.AppImage`, das auch `make gui-build` schreibt):

```bash
gh workflow run gui.yml --ref <branch> -f appimage=true
gh run download <run-id> -n appimage -D bin/
mv bin/blackup*.AppImage bin/blackup-gui.AppImage
```

Jeder Lauf hält sha256 und Änderungszeit des AppImages zusammen mit
`git rev-parse HEAD` in `out/desk-e2e/<run>/appimage.txt` fest und warnt (ohne
abzubrechen), wenn das AppImage älter ist als der letzte Commit, der `gui/`
ändert.

**Voraussetzungen:** Podman mit `podman-compose` oder Docker mit seinem
Compose-Plugin; Go und Python 3 (mit `venv`) auf dem Host.

**Starten:**

```bash
make gui-desktop-e2e                                  # beide Distributionsläufe, einmal
DESK_DISTROS=debian K=test_stage1 COUNT=3 make gui-desktop-e2e
```

| Variable | Standard | Bedeutung |
|---|---|---|
| `APPIMAGE` | `bin/blackup-gui.AppImage` | zu testendes AppImage; fehlt es, bricht der Lauf mit klarer Meldung ab |
| `DESK_DISTROS` | `fedora debian` | Distributionsläufe: `fedora` (GUI auf Fedora 44, alle Szenarien) und `debian` (GUI auf Debian 13, die distributionsabhängige Auswahl); der Peer läuft auf der jeweils anderen Distribution, der Hub immer auf Debian |
| `COUNT` | `1` | alles n-mal wiederholen |
| `K` | leer | pytest-`-k`-Ausdruck zur Testauswahl |
| `DESK_ENGINE` | `podman`, sonst `docker` | Container-Engine |
| `DESK_NET_MODE` | `disconnect` | wie ein Gerät in den Ausfallszenarien verschwindet: `disconnect` (Netz der Engine trennen), `link` (`ip link` im Container herunterfahren) oder `drop` (nftables verwirft alles). Der stille Hub-Ausfall nutzt immer `drop` |
| `DESK_RUN_LIMIT_S` | `2400` | Zeitlimit in Sekunden pro Distributionslauf |

Das Ziel baut ein statisches `blackup` und die zwei Images (nach dem ersten
Lauf aus dem Cache), legt `.venv-desk/` an (von Git ignoriert) und führt pytest
auf dem Host aus, ein Compose-Projekt pro Testmodul und Distributionslauf. Die
Zielwerte sind etwa 20 Minuten für den Fedora-Lauf und 8 Minuten für den
Debian-Lauf, zusammen also etwa 25 bis 30 Minuten für den Pflichtlauf; der
zuletzt gemessene Lauf dauerte etwa 13 Minuten für Fedora und 8
für Debian (Images im Cache). Jeder Test hat ein Limit von 600 Sekunden.

**Szenarien.** Die Geräte sind `gui` (das getestete AppImage), `peer` (ein
zweiter Desktop) und `hub` (Daemon, sshd und borg, kein Desktop). Mit
"Fedora" markierte Szenarien laufen nur im Fedora-Lauf, alle anderen in
beiden.

| Test | Prüft |
|---|---|
| `test_stage1.py::test_01` | die GUI startet, das Tray zeigt "Everything is fine", das Fenster die leere Übersicht |
| `test_stage1.py::test_02` | Daemon über die CLI gestoppt: Tray "Not running" innerhalb von 3 s, zuletzt bekannte Pools als "Unknown", die Übersicht mit übersetztem Grund |
| `test_stage1.py::test_03` | "Start blackup" aus dem Tray (Direktstart, ohne systemd); der Daemon überlebt das Beenden der GUI |
| `test_stage1.py::test_04` | Pool im Fenster erstellen, Einladungscode kopieren |
| `test_stage1.py::test_05` | Beitritt in der GUI auf `peer`, während beide Geräte schon verbunden sind; jedes zeigt den Namen des anderen |
| `test_stage1.py::test_06` | Fenster schliessen lässt Prozess und Tray weiterlaufen; "Open blackup" öffnet die Übersicht |
| `test_stage1.py::test_07` | auf Deutsch umstellen, Tray und "blackup läuft nicht" auf Deutsch, zurück zur Systemsprache |
| `test_stage1.py::test_08` | die Zwischenablage wird 60 s nach dem Kopieren des Codes geleert |
| `test_stage1.py::test_09` | eine Konfliktkopie aus gleichzeitigen Änderungen (Daemon auf `peer` solange gestoppt) stellt das Tray auf "One thing needs you"; "Keep the one in use for all" und Bestätigen im Fenster stellen es innerhalb von 15 s zurück auf "Everything is fine", und die Kopie ist auch auf `peer` weg |
| `test_stage1.py::test_10` | aufbewahrte ignorierte Dateien: "Open folder" startet `xdg-open` (ein Ersatzprogramm) mit genau ihrem Ordner und ohne die Variablen des AppImage; schlägt es fehl, sagt es das Fenster |
| `test_hub_network.py::test_00` | Fixture: Pool auf `gui`, `peer` und `hub`, Hub-Sicherung mit einem Archiv, eine lokale Version auf `gui` |
| `test_hub_network.py::test_01` | Hub auf der Seite "Hub & backup" einrichten, die `authorized_keys`-Zeile kopieren; Hub-Versionen werden sichtbar |
| `test_hub_network.py::test_02` | Versionen von diesem Gerät, vom Hub und aus der Sicherung; Wiederherstellen in einen im GTK-Dateidialog gewählten Ordner |
| `test_hub_network.py::test_03` (Fedora) | die sieben Statistikbalken tragen einen zugänglichen Text |
| `test_hub_network.py::test_04` (Fedora) | Remote-Einstellungen mit `deny`: das Hub-Formular ist nur lesbar |
| `test_hub_network.py::test_05` (Fedora) | Remote-Einstellungen mit `allow`: ein Speichern wird auf dem Hub angewendet und einmal in seinem Backup-Log festgehalten |
| `test_hub_network.py::test_06` (Fedora) | ein fehlgeschlagenes Hub-Backup steht nach einem Neustart der GUI in der Übersicht und stellt das Tray auf "One thing needs you"; sein Alarm erscheint als eine kurze Zeile, wird einmal gemeldet, führt zu "Hub & backup", lässt sich quittieren und löst sich, sobald die Hub-Sicherung wieder läuft |
| `test_hub_network.py::test_07` (Fedora) | `peer` geht offline, während beide Dateien ändern: die Mitgliederliste zeigt es, danach gleichen sich die Dateien mit einer Konfliktkopie und einer Benachrichtigung an |
| `test_hub_network.py::test_08` (Fedora) | stiller Hub-Ausfall (Pakete verworfen): "Earlier versions" zeigt den Hinweis mit dem Stand der Liste, die Version auf dem Hub ist mit Grund gesperrt, die auf diesem Gerät nicht; "Hub & backup" meldet den Ausfall, statt zu hängen; danach ist die Version auf dem Hub wieder zu haben |
| `test_explorer.py::test_01` | eine auf `peer` gelöschte Datei steht mit Zeitpunkt als "Deleted" in der Liste; "Bring back" fragt, dann ist die Datei mit Inhalt und Zeit auf allen Geräten zurück |
| `test_explorer.py::test_02` | der Stand des Backups zeigt einen Ordner, wie er war; "Reset folder" nennt die richtigen Zahlen, stellt die Inhalte auf allen Geräten wieder her, lässt die neue Datei stehen und bewahrt das Ersetzte auf |
| `test_explorer.py::test_03` | "Copy next to it": die Datei mit der Zeit der Version im Namen steht sofort in der Liste und liegt auf allen Geräten, das Original ist unverändert |
| `test_explorer.py::test_04` | die Suche findet eine gelöschte Datei in einem anderen Ordner |
| `test_explorer.py::test_05` | Hub weg: Hinweis mit dem Datum der Liste, Ansehen geht weiter, was auf diesem Gerät liegt, lässt sich zurücksetzen, der Rest ist mit Grund gesperrt; danach geht alles wieder |
| `test_explorer.py::test_06` | alle Zeilen eines Ordners mit 500 Dateien stehen im Accessibility-Baum, und die letzte lässt sich öffnen |
| `test_pause.py::test_01` | Fixture: Dateien gehen zwischen `gui` und `peer` in beide Richtungen; das Tray bietet die drei Pausen an |
| `test_pause.py::test_02` | "Until I resume" aus dem Tray: "Paused until you resume" in Tray und Fenster, und 15 s lang geht eine neue Datei in keine Richtung |
| `test_pause.py::test_03` | Pool erstellen während der Pause wird mit einem Satz und "Resume" abgelehnt |
| `test_pause.py::test_04` | "Resume" aus dem Tray: die Dateien kommen an, "Everything is fine", keine Konfliktkopie |
| `test_update.py::test_01` | eine neue Version wird einmal angeboten |
| `test_update.py::test_02` | "Update now" ersetzt Daemon und GUI |
| `test_update.py::test_03` | eine kaputte neue Version geht auf die alte zurück |

**Ergebnisse und Artefakte** liegen in `out/desk-e2e/<run>/<n>/<distro>/`,
wobei `<run>` die Startzeit in UTC und `<n>` die Wiederholung ist. Jeder
Distributionslauf hinterlässt dort `junit.xml`. Bei Erfolg ist das alles. Ein
fehlgeschlagener Test legt einen Ordner `<test>/` an mit, pro Desktop-Gerät
(`gui`, `peer`), AT-SPI-Baum (`<role>-tree.txt`) und Tray-Menü
(`<role>-tray.json`); pro Gerät (`gui`, `peer`, `hub`) eine Kopie von `~/.desk`
in `<role>-desk/` (seine Logs; auf den Desktop-Geräten die Logs von Daemon, GUI
und Benachrichtigungen und das Bildschirmfoto `shot.png`) und das Log eines von
der GUI gestarteten Daemons (`<role>-gui-started-daemon.log`); vom Hub
ausserdem das Backup-Log jedes Pools (`hub-backup-log.txt`) und sein sshd-Log
(`hub-sshd.log`). Was
sich nicht einsammeln liess, ersetzt eine `*.error`-Datei. Starten schon die
Container nicht, landen dieselben Dateien in `setup-<project>/`.

**Grenzen:** Xvfb ohne Fenstermanager und Panel, nicht der echte KDE-Desktop
(Fenstersymbol, Start über das Menü und Autostart nach dem Login bleiben ein
kurzer manueller Check vor einem Release); die Container haben kein systemd,
darum ist nur der Direktstart-Pfad eines von der GUI gestarteten Daemons
abgedeckt, nicht `systemd-run --user --scope`; Mail- und ntfy-Zustellung sind
nicht abgedeckt (Integrationstest `TestB8`, `internal/notify`-Tests, E2E Phase 3);
kein Windows und kein macOS.

## 6. Vor einem Merge

Jede Änderung läuft über einen eigenen Branch und Pull Request; `main` bleibt
grün. Vor dem Merge lokal:

| Änderung | Prüfung |
|---|---|
| nur Dokumentation | `make doc-links`, und `make site` mit den Filmen |
| `site/` | `make site` mit den Filmen |
| Go-Code oder Skripte | `make lint test`, dann `make integration` (oder `make check` für alles) |
| `gui/` | `make gui-lint gui-test`, dazu `make gui-e2e` bei geänderten Abläufen |
| `gui/`, `internal/model`, `internal/api` oder der Watch-Stream | zusätzlich `make gui-desktop-e2e` mit beiden Distributionsläufen, auf einem AppImage aus der CI vom getesteten Commit |
| `internal/model` | `make gen-ts` und `gui/src/lib/gen/model.ts` committen (sonst schlägt `make check-gen` fehl) |

Tests, die ein echtes Syncthing brauchen, prüfen `exec.LookPath("syncthing")`
und überspringen sich sonst; ein grüner Lauf ohne Syncthing im `PATH` beweist
also wenig. `make integration` auf einem Rechner laufen lassen, der es hat.

## 7. CI

GitHub Actions ist bewusst klein gehalten. Die Integrationstests laufen lokal.

| Workflow | Auslöser | Macht |
|---|---|---|
| `.github/workflows/ci.yml` | Pull Requests nach `main`, ausser Änderungen nur an `*.md`, `docs/**`, `gui/**` oder `site/**`; manueller Start | `make lint`, `make test`; der Job `integration` (`make integration` mit Syncthing v2.1.3) läuft nur bei manuellem Start (`workflow_dispatch`) |
| `.github/workflows/gui.yml` | Pull Requests, die `gui/**`, `internal/model/**`, `tygo.yaml`, `Makefile` oder den Workflow selbst ändern; manueller Start | `make gui-lint`, `make gui-test` auf ubuntu-24.04; mit `-f appimage=true` zusätzlich `make gui-build` und das Artefakt `appimage` (7 Tage aufbewahrt) |
| `.github/workflows/release.yml` | Push eines Tags `v*` | baut den Daemon (`CGO_ENABLED=0`) und das AppImage auf ubuntu-24.04 und veröffentlicht das GitHub-Release |
| `.github/workflows/site.yml` | Push auf `main` und Pull Requests nach `main`, die `docs/**`, `site/**` oder den Workflow selbst ändern; manueller Start | `make site` mit den Filmen des Branches `site-films`; auf `main` wird das Ergebnis mit GitHub Pages veröffentlicht |

```bash
gh workflow run ci.yml --ref <branch>                     # Lint, Unit und Integration bei Bedarf
gh workflow run gui.yml --ref <branch> -f appimage=true   # AppImage von <branch>
```

**AppImages werden nur in der CI gebaut.** Der Runner ist ubuntu-24.04
(glibc 2.39), darum startet das AppImage auch auf Debian 13 (glibc 2.41) und
Fedora 44. Ein auf einem Entwicklungsrechner mit neuerer glibc gebautes
AppImage würde auf älteren Systemen nicht starten. `make gui-build` bleibt für
lokale Versuche; sein Ergebnis nie testen oder ausliefern.

## 8. Release

Ein Release ist ein Tag `v<major>.<minor>.<patch>` auf `main`. Der
Release-Workflow baut und veröffentlicht; nichts wird von Hand hochgeladen.

1. **Prüfungen auf dem Release-Commit** (zusätzlich zu denen vor jedem Merge):
   - `make lint test gui-lint gui-test`
   - `make gui-e2e`
   - `COUNT=5 make integration`
   - `make integration-prev`
   - `make gui-desktop-e2e` mit beiden Distributionsläufen, auf einem
     AppImage aus der CI, gebaut aus diesem Commit
   - der kurze manuelle Check auf einem echten KDE-Desktop: Fenstersymbol,
     Start über das Menü, Autostart nach dem Login (Xvfb kann das nicht
     zeigen)
2. **Pull Request für die Version:** die Version in `gui/package.json`,
   `gui/src-tauri/tauri.conf.json` und `gui/src-tauri/Cargo.toml` setzen,
   dann die Lock-Dateien auffrischen (`cd gui && npm install --package-lock-only`;
   `cargo update -p blackup-gui --manifest-path gui/src-tauri/Cargo.toml`).
   Der Daemon braucht keine Anpassung: seine Version ist der Tag
   (`git describe`). (Der Release-Workflow schreibt den Tag ausserdem in
   `tauri.conf.json`, das AppImage trägt also immer die Version des Tags.)
3. **Taggen und pushen:**

   ```bash
   git switch main && git pull --ff-only
   git tag -a vX.Y.Z -m "blackup X.Y.Z: <summary>"
   git push origin vX.Y.Z
   gh run watch --exit-status $(gh run list --workflow release.yml --limit 1 --json databaseId -q '.[0].databaseId')
   ```

4. **Assets prüfen:**

   ```bash
   d=$(mktemp -d) && cd "$d"
   gh release download vX.Y.Z --repo masteradmin-ch/blackup
   sha256sum -c SHA256SUMS
   ./blackup-linux-amd64 version
   ```

   Das Release enthält `blackup-linux-amd64` (+ `.sha256`),
   `blackup-gui-linux-amd64.AppImage`, `blackup.service.in`,
   `blackup-gui.desktop.in`, `blackup-gui.png` und `SHA256SUMS`; genau das lädt
   und prüft `scripts/install.sh`.
5. **Ausrollen:** zuerst der Hub, mit `scripts/hub/setup.sh` aus einem
   Checkout des neuen Tags (es baut aus dem Arbeitsverzeichnis; siehe
   [hub.de.md](hub.de.md)), dann die Clients nacheinander mit
   `scripts/install.sh --version vX.Y.Z`. Nach jedem Gerät prüfen, dass alle
   Mitglieder weiterhin `UP-TO-DATE` sind.

## 9. Dokumentation

- Englisch ist die Hauptsprache. Jede Seite hat einen deutschen Zwilling
  `*.de.md` mit demselben Aufbau, aktualisiert im selben Pull Request
  (Schweizer Schreibweise: "ss", kein "ß").
- `make doc-links` (Teil von `make lint`) prüft jeden relativen Link und
  Anker. Wer eine Überschrift umbenennt, auf die andere Seiten verlinken,
  behält den alten Anker mit einem expliziten `<a id="…"></a>`.
- Beispiele verwenden Platzhalter, nie echte Adressen, Passwörter oder Tokens.
- Diagramme: das in sich geschlossene HTML in `docs/diagrams/` bearbeiten
  (Inline-CSS, feste Breite 1200 px), dann die PNGs mit
  `bash scripts/render-diagrams.sh` rendern (Node.js; Playwright lädt
  Chromium einmal herunter) und beides committen.
- Die Doku beschreibt den aktuellen Stand und muss für sich allein
  verständlich sein.

### Die Website

Die Website wird aus denselben Dateien gebaut: `site/` (Astro mit Starlight,
eigenes `package.json`) enthält nur das Aussehen, die Navigation und die
Startseite.

- Eine Seite der Anleitung ist `docs/guide/<slug>.md` mit dem Zwilling
  `<slug>.de.md`. Die Slugs stehen in [site/SLUGS.md](../site/SLUGS.md); eine
  neue Seite wird in `site/pages.mjs` eingetragen, danach in `site/`
  `npm run slugs` ausführen.
- Ein Film ist ein Link allein auf seiner Zeile:
  `[Film: Eine Stunde pausieren](https://blackup.app/films/de/pause.mp4)`.
  Der Build macht daraus ein Video mit dem Text als Beschriftung.
- Der Build bricht ab bei einem kaputten Link, einem fehlenden Anker oder
  Bild, einer Seite, die in der Navigation fehlt, einem fehlenden Film und bei
  allem, was von einem anderen Server geladen würde. Geplante Seiten, die es
  noch nicht gibt, werden aufgelistet und weggelassen.
- Die Startseite nimmt die Version aus `gui/package.json` und den
  Installationsbefehl aus `docs/guide/install.md`. Das Bild, das Chats neben
  einem Link zeigen, ist `site/social/preview.html`, gerendert mit
  `bash site/social/render.sh`; beides committen.

```bash
make site-dev                             # beim Schreiben ansehen; fehlende Filme und Seiten sind erlaubt
SITE_FILMS=/pfad/zu/filmen make site      # wie in der CI
cd site && npm run preview                # die fertige Website, mit Suche
```

| Variable | Bedeutung |
|---|---|
| `SITE_URL`, `SITE_BASE` | Adresse und Pfad, unter denen die Website liegen wird; Vorgabe `https://blackup.app` und `/` |
| `SITE_FILMS` | Ordner mit `en/<name>.mp4`, `en/<name>.jpg` (dem Standbild) und demselben in `de/`; Vorgabe `site/films` |
| `SITE_ALLOW_MISSING_FILMS=1`, `SITE_ALLOW_MISSING_PAGES=1` | einen Platzhalter zeigen, oder blossen Text statt eines Links, statt abzubrechen |

Die Filme liegen nicht auf `main`, sondern auf dem Branch `site-films`. Er hat
einen einzigen Commit, der jedes Mal ersetzt wird, damit alte Filme nicht im
Verlauf bleiben:

```bash
d=$(mktemp -d) && cp -r /pfad/zu/filmen/. "$d" && cd "$d"
git init -qb site-films && git add . && git commit -qm "Films"
git push --force git@github.com:masteradmin-ch/blackup.git site-films
gh workflow run site.yml --repo masteradmin-ch/blackup   # neue Filme starten ihn nicht
```

Der Workflow `site.yml` veröffentlicht jede Änderung auf `main` mit GitHub
Pages (Einstellungen des Repositorys, Pages, Quelle "GitHub Actions") und fragt
Pages nach der Adresse; nach einem Wechsel der Domain genügt ein neuer Lauf.
