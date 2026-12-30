# blackup

> **Hinweis:** Dies ist die deutsche Übersetzung von [README.md](README.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

blackup hält beliebige Ordner zwischen deinen Linux-Rechnern synchron, ohne
Cloud und ohne zentralen Server. Darunter arbeitet
[Syncthing](https://syncthing.net); blackup steuert dafür eine **eigene,
separate Syncthing-Instanz** (eigenes Home-Verzeichnis, eigene GUI/API,
eigener Port), und ein Syncthing, das der Benutzer bereits betreibt, bleibt
unberührt. Darüber legt blackup **Pools**: Ein Rechner erstellt aus einem
Ordner einen Pool und erhält einen Einladungscode. Wer den Code hat, tritt
bei, mit einem Zielordner nach eigener Wahl. Ein Rechner kann in beliebig
vielen Pools sein.

Ein dauerhaft laufender **Hub** (zum Beispiel ein kleiner VPS) verbindet
Geräte, die nie gleichzeitig online sind, und sichert die Pools verschlüsselt
mit [borg](https://www.borgbackup.org) auf eine Storage Box; wenn etwas
schiefgeht, meldet er es per ntfy, Mail oder Uptime Kuma. Frühere Stände
holst du mit `blackup pool versions`/`pool restore` zurück, auch vom Laptop
aus über den Hub.

blackup bedienst du mit der CLI oder mit einer **GUI** (Tray-Symbol und
Fenster für die Clients), die zeigt, ob deine Pools synchron sind, und mit
der du Pools erstellen und ihnen beitreten, Geräte einladen, Versionen
durchsuchen und wiederherstellen sowie die Sicherungen und Alarme des Hubs
prüfen kannst. Die GUI ist ein Client desselben lokalen Daemons, alles, was
sie kann, kann auch die CLI.

**Stand:** v0.7.0 (2026-12-29). Die Phasen 1 bis 4 sind gebaut und
abgenommen: Sync-Pools und CLI, Hub mit Verlauf und Statistik, Sicherung mit
borg, Benachrichtigungen, Versionen und Wiederherstellen sowie die GUI.
Im Alltag im Einsatz seit Oktober 2026. Als Nächstes: Phase 5, Härtung und
Multi-Pool-Feinschliff (Randfälle wie flatternde Netze, Konfliktanzeige,
mehrere Pools im Alltag).

## Dokumentation

| Du bist | Lies in dieser Reihenfolge |
|---|---|
| **Neu dabei** | dieses README (Installation, Schnellstart) → [GUI](docs/gui.de.md) oder für die CLI die [Befehlstabelle](#befehle) → [Dateien zurückholen](docs/backup.de.md#6-versionen-und-wiederherstellen) → [Betriebsanleitung](docs/operation.de.md) (Updates, Fehlersuche) |
| **Hub-Betreiber** | [Hub-Anleitung](docs/hub.de.md) (Produktiv einrichten, der Reihe nach) → [Sicherung und Alarme](docs/backup.de.md) (Abschnitte 1–5, Notfälle in 7) → [Betriebsanleitung](docs/operation.de.md#2-aktualisieren) (Updates) |
| **Entwickler** | [Entwicklerhandbuch](docs/development.de.md) → [Architektur](docs/architecture.de.md) |

Alle Seiten:

| Seite | Was drinsteht |
|---|---|
| [docs/operation.de.md](docs/operation.de.md) | Installationsvarianten, Updates, Referenz zu `config.json`, Betrieb ohne systemd, Fehlersuche, Deinstallieren |
| [docs/gui.de.md](docs/gui.de.md) | die GUI: Tray, Fenster, Einstellungen, Dateien |
| [docs/hub.de.md](docs/hub.de.md) | den Hub einrichten und betreiben |
| [docs/backup.de.md](docs/backup.de.md) | Sicherungsregeln, Benachrichtigungen, Versionen und Wiederherstellen, borg im Notfall |
| [docs/architecture.de.md](docs/architecture.de.md) | wie blackup innen funktioniert (mit Diagrammen) |
| [docs/development.de.md](docs/development.de.md) | Werkzeuge, make-Targets, Tests, CI, Releases |

## Voraussetzungen

- Linux (Release-Builds gibt es für amd64), mit systemd für den
  Hintergrunddienst (ohne systemd siehe [Betrieb ohne systemd](docs/operation.de.md#4-betrieb-ohne-systemd))
- Syncthing ≥ 2.0. Fedora: `sudo dnf install syncthing`. Debian und Ubuntu
  liefern 1.x aus (zu alt): das
  [apt-Repository von Syncthing](https://apt.syncthing.net) oder dessen
  Release-Binary verwenden (siehe
  [`syncthing_path`](docs/operation.de.md#3-konfiguration))
- `curl` für `scripts/install.sh`
- Zum Bauen aus dem Quellcode: Go ≥ 1.26 (`sudo dnf install golang`)
- Nur auf dem Hub: borg 1.4.5, das `scripts/hub/backup-setup.sh` einrichtet
  (siehe [docs/hub.de.md](docs/hub.de.md))

## Installation

Auf jedem Client, einer nach dem anderen, aus einem Checkout dieses
Repositorys:

```bash
scripts/install.sh                 # latest release: daemon + GUI
scripts/install.sh --no-gui        # daemon only (headless client)
```

Das Skript lädt das Release mit `curl` herunter (ohne Anmeldung), prüft jede Datei gegen
`SHA256SUMS`, installiert `blackup` und `blackup-gui` (ein AppImage, kein
root nötig) samt Menüeintrag nach `~/.local/bin`, schreibt die
systemd-User-Unit und (re)startet den Daemon. Beim ersten Start legt die GUI
einen Autostart-Eintrag an (nur Tray-Symbol), der sich in der GUI abschalten
lässt.

**Aktualisieren** ist derselbe Befehl: `scripts/install.sh` noch einmal
ausführen. Es ersetzt die Dateien atomar, schreibt die Unit neu und startet
den Daemon neu. Der Hub wird stattdessen mit `scripts/hub/setup.sh`
installiert und aktualisiert, nie mit `install.sh`, und er kommt zuerst dran
(siehe [Aktualisieren](docs/operation.de.md#2-aktualisieren)).

**Aus dem Quellcode** (nur der Daemon, braucht Go):

```bash
git clone https://github.com/masteradmin-ch/blackup.git
cd blackup
make install                       # ~/.local/bin/blackup + systemd user unit
systemctl --user enable --now blackup
blackup status
```

Alle Optionen von `install.sh`, die installierten Dateien, eine ganz
manuelle Installation aus den Release-Dateien, Offline-Installationen und
den Dienst ohne Anmeldung laufen lassen:
[docs/operation.de.md](docs/operation.de.md#1-installieren).

## Schnellstart

Auf dem ersten Rechner:

```bash
blackup pool create projekte --path ~/projects
```

Den ausgegebenen Code (`BLK1-…`) privat weitergeben (z. B. per Signal). Auf jedem weiteren Rechner:

```bash
blackup pool join 'BLK1-…' --path ~/projects
blackup pool show projekte
```

Sobald alle Geräte drin sind: `blackup pool close projekte`.

Ohne `--path` landet der Pool in `~/blackup/<Poolname>` (die Einstellung
`default_pool_dir`); dieser Ordner muss leer sein oder fehlen. **Vorsicht:**
Ist `~/blackup` auf diesem Rechner schon etwas anderes (zum Beispiel dein
Checkout dieses Repositorys), gib immer `--path` an oder setze vorher
[`default_pool_dir`](docs/operation.de.md#3-konfiguration). Mit `-` als Code
liest `pool join` ihn von der Standardeingabe, so landet er nie in der
Shell-History: `blackup pool join - --path ~/projects`.

## Befehle

`<pool>` ist der Name, die ID oder der Anfang der ID (mindestens 4 Zeichen). Passt mehreres,
gewinnt die genaue ID, dann der Name. Neue Pools (`create`, `join`) können deshalb keinen
Namen haben, der wie eine Pool-ID aussieht: 16 Zeichen, nur a bis z und 2 bis 7. Hat der
Pool, dem du beitrittst, einen solchen Namen, wähle mit `--name` einen anderen. Ein Pool, der
schon so heisst, behält seinen Namen und geht wie bisher; nur wenn sein Name die ID eines
anderen Pools auf diesem Gerät ist, meint der Name diesen anderen. Nimm dann seine eigene ID
(`blackup pool list --json` oder die Seite des Pools im Fenster).

| Befehl | Wirkung |
|---|---|
| `blackup status` | Dienst, Syncthing und alle Pools |
| `blackup pause [--for 1h\|--until 18:00]` / `resume` | Synchronisieren auf diesem Gerät eine Weile anhalten ([Details](docs/operation.de.md#6-pausieren)) |
| `blackup pool list` / `show <pool>` | Übersicht / Details samt Mitgliedern |
| `blackup pool create <name> --path <folder>` | Pool erstellen, Code ausgeben |
| `blackup pool join <code>\|- [--path <folder>] [--name <n>]` | einem Pool beitreten (`-`: Code von der Standardeingabe; Standardordner `~/blackup/<pool>`; `--name`: anderer lokaler Name) |
| `blackup pool invite <pool>` | aktuellen Code anzeigen |
| `blackup pool open` / `close <pool>` | Beitritt erlauben / sperren |
| `blackup pool leave <pool>` | austreten (die Dateien bleiben) |
| `blackup pool remove <pool> <device>` | ein Gerät entfernen, der Code wird erneuert |
| `blackup pool conflicts <pool>` | auf zwei Geräten zugleich geänderte Dateien; `… resolve` geht sie durch |
| `blackup pool ignores <pool> [add\|remove\|edit] …` | Ausschlussliste |
| `blackup pool set <pool> --keep-versions <duration>\|off` | Aufbewahrung lokaler Versionen (Standard 7 Tage, z. B. `14d`, `36h`) |
| `blackup pool pending <pool> [--device <device>]` | ausstehende Dateien (eigene oder die eines Mitglieds) |
| `blackup pool history <pool> [--since …] [--device …] [--path …]` | Änderungsverlauf (lokal gespeichert, nicht synchronisiert) |
| `blackup stats` / `blackup pool stats <pool>` | Transferstatistik pro Peer / Änderungen und Sync-Stand pro Pool |
| `blackup pool events <pool>` | das Pool-Ledger, lesbar (nie das Geheimnis) |
| `blackup device name [<name>]` | Gerätenamen anzeigen/setzen |
| `blackup device addresses [set <addr>...\|clear]` | feste Adressen dieses Geräts (z. B. für einen Hub) |
| `blackup update [--yes]` | die neueste Version installieren und den Daemon neu starten; bei einem Fehler geht es von selbst zurück |
| `blackup update --check \| --auto-check on\|off` | nach einer neuen Version suchen oder die tägliche Suche schalten |
| `blackup device git-settings [--apply]` | die Git-Einstellungen zeigen oder setzen, die synchronisierte Repositories brauchen |
| `blackup pool versions <pool> <path>` | frühere Versionen einer Datei / Stände eines Ordners (auch gelöschte) |
| `blackup pool browse <pool> [folder] [--at <time>] [--search <text>]` | einen Pool durchsehen, auch wie er früher war, mit dem Gelöschten |
| `blackup pool restore <pool> <path>... (--at <time>\|--version <id>) [--to <folder>\|--in-place\|--beside] [--dry-run]` | einen früheren Stand zurückholen (Standard: neuer Ordner unter `~/blackup-restore`; `--beside`: eine Kopie neben dem Original; `--dry-run`: nur zeigen, was passieren würde) |
| `blackup backup init\|enable\|disable\|set\|status\|run\|log\|env\|reindex …` | Sicherung mit borg auf diesem Gerät (normalerweise nur auf dem Hub) |
| `blackup backup status\|set <pool> --via-hub …` | auf einem Client: die Backup-Einstellungen des Hubs für die Pools dieses Geräts anzeigen oder ändern, sofern der Hub es erlaubt |
| `blackup backup remote-settings allow\|deny\|status` | auf dem Hub: Pool-Mitgliedern erlauben, die Backup-Einstellungen ihrer Pools innerhalb von Grenzen zu ändern |
| `blackup backup remote set <hub>` / `show` / `clear` | einen Hub nach Versionen, Wiederherstellungen und Alarmen fragen |
| `blackup notify set\|enable\|disable\|test\|status\|history\|ack\|stale …` | Alarme und Kanäle (ntfy, Mail, Uptime Kuma) |
| `blackup completion bash\|zsh\|fish\|powershell` | ein Skript für die Shell-Vervollständigung ausgeben (Einrichtung: [docs/operation.de.md](docs/operation.de.md#16-shell-vervollständigung)) |
| `blackup version` | Version des Binaries |
| `blackup daemon` | den Hintergrunddienst im Vordergrund ausführen (normalerweise macht das systemd) |

Alle Befehle akzeptieren `--json`; `blackup <command> --help` zeigt alle
Optionen. Sicherung, Benachrichtigungen, Versionen und Wiederherstellen mit
Optionen und Rezepten: [docs/backup.de.md](docs/backup.de.md). Die GUI bietet
dieselben Funktionen: [docs/gui.de.md](docs/gui.de.md).

## Hub und Sicherung

Für einen dauerhaft laufenden Knoten (z. B. auf einem VPS), der Geräte
verbindet, die nie gleichzeitig online sind, und die Pools sichert. Er läuft
unter einem eigenen Dienstbenutzer ohne `sudo`; die Skripte laufen auf deinem
eigenen Rechner und richten den Hub per SSH ein (Anleitung:
[docs/hub.de.md](docs/hub.de.md), alle Schritte der Reihe nach unter
["Produktiv einrichten"](docs/hub.de.md#produktiv-einrichten)):

- `scripts/hub/create-service-user.sh`: einmalig, als Admin: Dienstbenutzer,
  Linger, Firewall-Regel
- `scripts/hub/setup.sh`, `join.sh`, `remove.sh`: die Instanz einrichten oder
  aktualisieren, einem Pool beitreten, abbauen (als Dienstbenutzer)
- `scripts/hub/backup-setup.sh`: borg und den Storage-Box-Zugang einrichten,
  danach `blackup backup enable <pool>` auf dem Hub
- `scripts/hub/allow-restore.sh`: einen Client für Wiederherstellungen über
  den Hub berechtigen

Was gesichert wird, Benachrichtigungen, Wiederherstellen (mit Rezepten) und
der Notzugriff direkt mit borg: [docs/backup.de.md](docs/backup.de.md).

## Wie blackup mit deinen Daten umgeht

- **Der Beitritt löscht nie etwas.** Der Zielordner darf schon Dateien
  enthalten: identische werden nicht übertragen, fehlende heruntergeladen,
  nur lokal vorhandene hochgeladen, abweichende als Konflikt behandelt.
- **Konflikte:** Die neuere Version behält den ursprünglichen Namen, die
  ältere bleibt als `…sync-conflict-…`-Datei erhalten (`blackup pool conflicts`).
- **Gelöschte/überschriebene Dateien** landen standardmässig für 7 Tage in `.stversions` im Pool-Ordner (pro Pool änderbar mit `blackup pool set <pool> --keep-versions <duration>|off`).
- **Ausschlussliste** (gilt für alle Geräte des Pools): standardmässig
  `node_modules`, `.venv`, `venv`, `__pycache__`, `target`, `dist`, `build`,
  `.next`, Caches und weitere. `.git` wird synchronisiert.
- **Der Einladungscode ist ein Schlüssel.** Wer ihn hat, kommt in den Pool, solange er offen ist.

## Wo blackup seine Daten ablegt

| Was | Standardort | Mit gesetztem `BLACKUP_HOME` |
|---|---|---|
| Einstellungen (`config.json`) | `~/.config/blackup/` | `$BLACKUP_HOME/` |
| Zustand: `state.json`, Syncthing-Home `syncthing/`, Pool-Steuerdaten `pools/`, Verlauf, `backup/`, `notify/`, `remote/`, `catalogue/` (0700) | `~/.local/state/blackup/` | `$BLACKUP_HOME/` |
| Daemon-Socket `blackup.sock` | `$XDG_RUNTIME_DIR/` (meist `/run/user/<uid>`), falls das der private Ordner des Benutzers ist; sonst `/run/user/<uid>/`, falls das der private Ordner des Benutzers ist, sonst der Zustandsordner | `$BLACKUP_HOME/` |
| GUI-Einstellungen `gui.json` / `gui-state.json` | `~/.config/blackup/` / `~/.local/state/blackup/` | `$BLACKUP_HOME/gui/` |
| Schlüssel für Wiederherstellungen über den Hub | `~/.ssh/blackup_restore` | `$BLACKUP_HOME/remote/id_ed25519` |
| wiederhergestellte Dateien (`restore_dir`) | `~/blackup-restore/` | gleich, ausser in `config.json` gesetzt |

`BLACKUP_HOME` ist für Tests und für mehrere unabhängige Instanzen auf
demselben Rechner gedacht; CLI, GUI und Daemon müssen alle denselben Wert
sehen ([warum](docs/operation.de.md#33-umgebungsvariablen)).

## Deinstallieren

```bash
systemctl --user disable --now blackup
rm -f ~/.local/bin/blackup ~/.local/bin/blackup-gui ~/.config/systemd/user/blackup.service
systemctl --user daemon-reload
```

Das lässt die Pool-Ordner und blackups eigenen Zustand in Ruhe. Menü-,
Symbol- und Autostart-Einträge der GUI, den Zustand und was du vorher tun
solltest (die Pools verlassen) beschreibt
[docs/operation.de.md](docs/operation.de.md#7-deinstallieren). Aus einem
Checkout entfernt `make uninstall` nur den Daemon und die Unit, nicht die
GUI.

## Entwicklung

```bash
make lint test    # Go unit tests, shell and Python tests, linters, doc link check
make check        # lint, unit, GUI lint/unit and integration tests (before every merge)
```

Werkzeuge, [alle make-Targets](docs/development.de.md#3-make-targets), die
Testebenen, CI, der Release-Ablauf und die Regeln für die Dokumentation:
[docs/development.de.md](docs/development.de.md).

## Lizenz

[MIT](LICENSE). blackup startet Syncthing und borg als eigenständige Programme;
für sie gelten deren eigene Lizenzen.
