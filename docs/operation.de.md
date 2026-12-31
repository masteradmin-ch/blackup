# blackup auf einem Client betreiben

> **Hinweis:** Dies ist die deutsche Übersetzung von [operation.md](operation.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

Diese Anleitung ist für alle, die blackup auf einem Client installieren und
betreuen: installieren, aktualisieren, konfigurieren, ohne systemd
betreiben, Probleme beheben und wieder entfernen. Der Hub wird mit eigenen
Skripten eingerichtet und aktualisiert ([hub.de.md](hub.de.md)); Sicherung und
Wiederherstellen stehen in [backup.de.md](backup.de.md), die GUI in
[gui.de.md](gui.de.md).

Inhalt:

1. [Installieren](#1-installieren): `install.sh`, aus dem Quellcode, von Hand, offline, Linger, Shell-Vervollständigung
2. [Aktualisieren](#2-aktualisieren): Clients, Reihenfolge mit dem Hub, von v0.3 auf v0.4
3. [Konfiguration](#3-konfiguration): Referenz zu `config.json`, Umgebungsvariablen
4. [Betrieb ohne systemd](#4-betrieb-ohne-systemd)
5. [Fehlersuche](#5-fehlersuche): Logs, Daemon-Start, Verbindungen, Beitritte, Pool-Fehler, Konflikte
6. [Pausieren](#6-pausieren): `pause` und `resume`, was anhält, zurück zu einer älteren Version
7. [Deinstallieren](#7-deinstallieren)

## 1. Installieren

### 1.1 Mit `install.sh`

Der normale Weg für Clients. Er braucht einen Checkout dieses Repositorys,
`curl` und `sha256sum`; keine Anmeldung, kein root.

```bash
scripts/install.sh [--version vX.Y.Z] [--no-gui] [--no-service] [--from DIR] [--prefix DIR]
```

| Option | Wirkung |
|---|---|
| (keine) | neuestes Release, Daemon und GUI |
| `--version v0.8.0` | ein bestimmtes Release-Tag |
| `--no-gui` | nur der Daemon (Client ohne Bildschirm) |
| `--no-service` | die systemd-Unit nicht anfassen und den Daemon nicht neu starten |
| `--from DIR` | die Release-Dateien aus `DIR` nehmen statt herunterladen (offline, siehe 1.4) |
| `--prefix DIR` | unter `DIR` statt `~/.local` installieren (Testinstallationen). Schliesst `--no-service` ein, und Menüeintrag und Symbol landen unter `DIR/share` |

Was es tut, in dieser Reihenfolge:

1. lädt die Release-Dateien herunter (oder kopiert sie aus `--from`) und
   prüft jede Datei gegen `SHA256SUMS`; bei einer Abweichung wird nichts
   installiert. Das schützt vor kaputten oder unvollständigen Downloads,
   nicht vor einem kompromittierten Release, denn die Summen stammen aus
   demselben Release;
2. ersetzt jede Datei atomar (ein laufender Daemon behält sein altes Binary,
   bis er neu startet);
3. schreibt die systemd-User-Unit aus der Vorlage des Releases, aktiviert sie bei
   der ersten Installation (ein Update lässt eine von dir deaktivierte Unit
   deaktiviert) und startet den Daemon neu. Ohne systemd-User-Sitzung gibt es den Befehl
   aus, mit dem du den Daemon selbst neu startest (siehe
   [Abschnitt 4](#4-betrieb-ohne-systemd));
4. sagt in seinen letzten Zeilen, was fehlt: Syncthing 2 und, mit der GUI,
   glibc 2.39. Installiert wird trotzdem.

Standardorte (Menüeintrag und Symbol folgen `$XDG_DATA_HOME`, die Unit folgt
`$XDG_CONFIG_HOME`):

| Datei | Was |
|---|---|
| `~/.local/bin/blackup` | Daemon und CLI |
| `~/.local/bin/blackup-gui` | die GUI, ein AppImage (nicht mit `--no-gui`) |
| `~/.local/share/applications/blackup-gui.desktop` | Menüeintrag "blackup" |
| `~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png` | sein Symbol |
| `~/.config/systemd/user/blackup.service` | Daemon-Unit (nur wo eine systemd-User-Sitzung läuft) |

Beim ersten Start legt die GUI zusätzlich
`~/.config/autostart/blackup-gui.desktop` an (Start bei der Anmeldung, nur
Tray). Ohne FUSE, etwa in Containern, startet der Menüeintrag das AppImage
mit `APPIMAGE_EXTRACT_AND_RUN=1`. Mehr zur GUI: [gui.de.md](gui.de.md).

### 1.2 Aus dem Quellcode

Baut und installiert nur den Daemon (keine GUI); braucht Go ≥ 1.26 (alle
Werkzeuge stehen in [development.de.md](development.de.md#1-werkzeuge)):

```bash
make install                         # ~/.local/bin/blackup + ~/.config/systemd/user/blackup.service
systemctl --user enable --now blackup
```

`PREFIX=…` und `UNITDIR=…` ändern die beiden Zielordner. `make install`
startet einen laufenden Daemon nicht neu: nach einem Update
`systemctl --user restart blackup` ausführen.

### 1.3 Von Hand aus dem Release

Jedes Release (Tag `v*`) enthält diese Dateien:

| Datei | Was |
|---|---|
| `blackup-linux-amd64` | Daemon und CLI |
| `blackup-gui-linux-amd64.AppImage` | die GUI |
| `blackup.service.in` | Vorlage der systemd-User-Unit (`@BINDIR@` = Ordner des Binaries) |
| `blackup-gui.desktop.in`, `blackup-gui.png` | Vorlage des Menüeintrags und Symbol |
| `SHA256SUMS` | Summen der fünf Dateien oben |
| `blackup-linux-amd64.sha256` | Summe nur des Daemons |

Ohne Checkout kannst du `install.sh` selbst holen und wie in 1.1 verwenden:

```bash
curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/v0.8.0/scripts/install.sh
bash install.sh --version v0.8.0
```

Oder seine Schritte von Hand ausführen (nur der Daemon):

```bash
mkdir -p ~/blackup-release && cd ~/blackup-release
gh release download v0.8.0 -R masteradmin-ch/blackup
sha256sum -c SHA256SUMS                              # every line must say OK
install -Dm755 blackup-linux-amd64 ~/.local/bin/blackup
mkdir -p ~/.config/systemd/user
sed "s|@BINDIR@|$HOME/.local/bin|" blackup.service.in > ~/.config/systemd/user/blackup.service
systemctl --user daemon-reload
systemctl --user enable --now blackup
blackup version && blackup status
```

### 1.4 Offline

Die Dateien auf einem anderen Rechner herunterladen (von der Release-Seite oder
mit `gh release download <tag> -R masteradmin-ch/blackup -D <dir>`), den Ordner hinüberkopieren und
dort `scripts/install.sh --from <dir>` ausführen. `--from` braucht jede
Datei, die die Installation verwendet, und `SHA256SUMS` (mit `--no-gui` nur
den Daemon, die Unit-Vorlage und `SHA256SUMS`).

### 1.5 Ohne Anmeldung laufen

Ein systemd-User-Dienst endet, wenn du dich abmeldest. Damit blackup
weiterläuft (Rechner, die immer laufen, Hubs):

```bash
sudo loginctl enable-linger $USER
```

### 1.6 Shell-Vervollständigung

`blackup completion <shell>` gibt ein Vervollständigungsskript für `bash`,
`zsh`, `fish` oder `powershell` aus. Für bash (mit dem Paket
`bash-completion`):

```bash
mkdir -p ~/.local/share/bash-completion/completions
blackup completion bash > ~/.local/share/bash-completion/completions/blackup
```

`blackup completion <shell> --help` erklärt die anderen Shells.

## 2. Aktualisieren

### 2.1 Clients

Ab v0.6:

```bash
blackup update                       # --yes does not ask
```

Der Befehl lädt das neueste Release, prüft jede Datei gegen dessen
Prüfsummen, ersetzt die installierten Dateien wie `install.sh` und startet den
Daemon neu. Was vorher lief, läuft wieder; ein gestoppter Daemon bleibt
gestoppt. Antwortet die neue Version nicht innert einer Minute, kommen die alten
Dateien und `config.json` zurück, die alte Version läuft wieder, und der Befehl
endet mit Status 1 und dem Grund. `Ctrl-C` bricht nur ab, solange noch keine
Datei ersetzt ist. Ein Update während einer [Pause](#6-pausieren) zeigt nicht, ob
Syncthing startet; das zeigt sich beim Fortsetzen.

Er verweigert und ändert nichts, wenn blackup nicht von `install.sh` installiert
wurde (Build in einem Checkout, Paket, Hub), wenn der laufende Daemon ein anderes
Programm ist als das installierte, und bei Entwicklungs-Builds. Zu einer älteren
Version führt er nie zurück. Fällt während des Updates der Strom aus,
`blackup update` noch einmal ausführen: Es bringt das Update zu Ende oder geht
zurück und startet den Daemon, falls er lief. Wurde `config.json` zurückgeholt, liegt die
ersetzte unter `~/.local/state/blackup/update/config-replaced-<time>.json`.

Von Hand zu einer älteren Version: [6.6](#66-zurück-zu-einer-version-ohne-pause).

Um zu v0.6 selbst zu kommen, oder als anderer Weg: die Installation noch einmal
ausführen; sie ersetzt die Dateien, schreibt die Unit neu und startet den
Daemon neu:

```bash
scripts/install.sh                   # or: --version vX.Y.Z, --no-gui as before
```

Mit `make install`: pullen, `make install` erneut ausführen und danach
`systemctl --user restart blackup`. Pool-Ordner, Einstellungen und Zustand
berührt ein Update nie.

blackup sucht einmal am Tag (und mit `blackup update --check`) nach einem neuen
Release und sagt es in `blackup status`. Es fragt die öffentliche API von GitHub
ohne Anmeldung und schickt nichts über dieses Gerät; GitHub sieht dessen
IP-Adresse, wie bei jeder Anfrage. Ohne Verbindung bleibt es still und behält das
letzte Ergebnis. Abschalten mit `blackup update --auto-check off`.

### 2.2 Reihenfolge: zuerst der Hub, dann die Clients einzeln

1. **Hub:** im Checkout auf das neue Tag wechseln und die Einrichtung des
   Hubs mit denselben Optionen wie bisher noch einmal ausführen. `setup.sh`
   baut blackup aus dem ausgecheckten Stand (braucht Go), deshalb muss das
   Tag ausgecheckt sein:

   ```bash
   git fetch --tags && git checkout v0.8.0
   scripts/hub/setup.sh <service-user>@<hub> [--jump <host>]
   git checkout main
   ```

   Es ersetzt die Binaries und die Unit und startet den Dienst neu;
   Einzelheiten in [hub.de.md, Abschnitt 5](hub.de.md#5-blackup-und-syncthing-aktualisieren).
2. **Clients**, einer nach dem anderen, mit "Jetzt aktualisieren" im Fenster
   ("Einstellungen", "Updates") oder `blackup update` (2.1). Jeden mit `blackup version` und `blackup status` prüfen, bevor der nächste
   drankommt.

Geräte mit verschiedenen Versionen synchronisieren weiter, während du die
Runde machst. So sieht ein Versionsunterschied aus:

| Situation | Was du siehst |
|---|---|
| ein Client ist neuer als der Hub | Funktionen, die der alte Hub nicht kennt, antworten "the hub runs an older blackup without this feature; update blackup on the hub" (Code `hub_unsupported`), zum Beispiel beim Ändern der Backup-Einstellungen des Hubs von einem Client aus |
| die GUI ist neuer als der Daemon auf demselben Gerät | die GUI meldet "blackup ist älter als dieses Fenster"; ein Update ersetzt beide zusammen, das passiert also nur nach einem unvollständigen Update |

### 2.3 Von v0.3 auf v0.4

- **Zuerst der Hub** wie in 2.2. Das Ändern der Backup-Einstellungen des Hubs
  von einem Client aus ist neu in v0.4 und bleibt aus, bis der Hub es erlaubt
  ([backup.de.md, Abschnitt 4.1](backup.de.md#41-backup-einstellungen-des-hubs-von-einem-client-ändern)).
- **Clients, die von Hand aus v0.3.0 installiert wurden** (das alte
  README-Rezept), können direkt auf `scripts/install.sh` wechseln: Es
  verwendet dieselben Pfade (`~/.local/bin/blackup`,
  `~/.config/systemd/user/blackup.service`) und überschreibt sie. Mit
  `--no-gui`, wenn das Gerät ohne GUI bleiben soll.
- **Die Unit hat sich** zwischen v0.3.0 und v0.4.0 **nicht geändert**, ein
  eigener Unit-Schritt ist also nicht nötig (`install.sh` schreibt sie
  ohnehin neu).

## 3. Konfiguration

blackup läuft ohne Konfigurationsdatei. Einstellungen stehen in
`~/.config/blackup/config.json` (mit `BLACKUP_HOME`:
`$BLACKUP_HOME/config.json`), einem JSON-Objekt; ein fehlender Schlüssel
heisst "Standard".

- Der Daemon liest die Datei nur beim Start. **Daemon stoppen, bearbeiten,
  wieder starten:** Der Daemon schreibt die Datei selbst, wenn du
  `blackup device name …` oder `blackup device addresses …` ausführst, und
  würde Änderungen überschreiben, die während seines Laufs gemacht wurden.
- Unbekannte Schlüssel sind ein Fehler, und der Daemon startet nicht (so
  fällt ein Tippfehler nie still auf einen Standardwert zurück). Die
  Ordner-Einstellungen (`default_pool_dir`, `restore_dir`) müssen absolute
  Pfade sein; `~` wird nicht aufgelöst. Die Programm-Einstellungen
  (`syncthing_path`, `borg_path`, `ssh_path`) dürfen auch ein blosser Name
  sein, der im `PATH` gesucht wird.

Beispiel (ein Gerät, dessen eigene Pools unter `~/sync` liegen, mit
Syncthing aus `~/.local/bin`):

```json
{
  "device_name": "laptop",
  "syncthing_path": "/home/you/.local/bin/syncthing",
  "default_pool_dir": "/home/you/sync"
}
```

### 3.1 Einstellungen

| Schlüssel | Standard | Bedeutung |
|---|---|---|
| `device_name` | Hostname | Name, den die anderen Mitglieder sehen; setzen mit `blackup device name <name>` |
| `syncthing_path` | `syncthing` (aus `PATH`) | das Syncthing-Binary (≥ 2.0). Einen absoluten Pfad setzen, wenn Syncthing nicht im `PATH` des Dienstes liegt oder das Paket der Distribution zu alt ist |
| `listen_addresses` | `["default"]` | wo blackups Syncthing lauscht; `default` ist TCP und QUIC auf Port 22000 plus Relays. Ein anderer Port, zum Beispiel wenn 22000 belegt ist: `["tcp://:22100", "quic://:22100", "dynamic+https://relays.syncthing.net/endpoint"]` |
| `announce_addresses` | keine | feste Adressen, die dieses Gerät seinen Pools bekannt gibt (`tcp://host:port`, `quic://host:port`); setzen mit `blackup device addresses set …` |
| `peer_addresses` | keine | pro Geräte-ID die einzigen Adressen, über die dieses Gerät erreicht wird; sie ersetzen für dieses Gerät die bekannt gegebenen Adressen und die Discovery, z. B. `{"<device-id>": ["tcp://203.0.113.5:22000"]}` |
| `disable_global_discovery` | `false` | die globalen Discovery-Server von Syncthing nicht nutzen |
| `disable_local_discovery` | `false` | im lokalen Netz keine Geräte ankündigen oder suchen |
| `disable_relays` | `false` | nie über Syncthing-Relays verbinden |
| `disable_nat` | `false` | keine Portweiterleitung per UPnP/NAT-PMP |
| `default_pool_dir` | `~/blackup` | Elternordner für `pool join` ohne `--path` (der Pool kommt nach `<default_pool_dir>/<Poolname>`, der leer sein oder fehlen muss) |
| `restore_dir` | `~/blackup-restore` | Standardziel von `pool restore` ohne `--to`/`--in-place`/`--beside` |
| `borg_path` | `borg` | das borg-Binary (Sicherungen, normalerweise nur auf dem Hub) |
| `ssh_path` | `ssh` | das ssh-Binary für borg und für Anfragen an den Hub |
| `update_check` | `true` | einmal am Tag nach einem neuen Release suchen; setzen mit `blackup update --auto-check on\|off` |

### 3.2 Takt-Einstellungen (für Tests)

Diese gibt es für die Tests; normalerweise bleiben sie ungesetzt. Werte in
Sekunden.

| Schlüssel | Standard | Was es taktet |
|---|---|---|
| `reconcile_interval_s` | 30 | wie oft der Daemon die Pools mit Syncthing abgleicht (Änderungen lösen es zusätzlich sofort aus) |
| `fs_watcher_delay_s` | 10 | Verzögerung von Syncthing, bevor es einen geänderten Ordner scannt |
| `reconnect_interval_s` | Syncthings eigener | wie oft Syncthing eine verlorene Verbindung neu versucht |
| `join_probe_timeout_s` | 60 | wie lange ein Mitglied auf das Beitrittsangebot eines unbekannten Geräts wartet |
| `join_ban_s` | 600 | wie lange ein Gerät mit ungültigem Beitrittsangebot gesperrt ist |
| `join_reject_after_s` | 120 | nach dieser Zeit ohne Aufnahme zeigt ein Beitritt `rejected` |
| `leave_notify_timeout_s` | 604800 (7 Tage) | wie lange ein austretendes Gerät wartet, bis ein Mitglied sein `left` gesehen hat |
| `removal_notice_s` | 604800 (7 Tage) | wie lange eine Entfernung, die nur aus der Meldung eines anderen Mitglieds bekannt ist, vorläufig bleibt |
| `stats_interval_s` | 60 | Messintervall der Transferstatistik |
| `backup_tick_s` | 60 | wie oft der Sicherungsplaner entscheidet |
| `notify_tick_s` | 60 | wie oft Alarme geprüft und verschickt werden |

### 3.3 Umgebungsvariablen

| Variable | Wirkung |
|---|---|
| `BLACKUP_HOME` | legt Konfiguration, Zustand und Socket unter einen Ordner (Tests, mehrere Instanzen auf einem Rechner); siehe die [Dateitabelle](guide/files-and-folders.de.md#die-dateien-von-blackup-selbst) |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME` | verschieben `~/.config` und `~/.local/state` wie üblich (ohne Wirkung, wenn `BLACKUP_HOME` gesetzt ist) |
| `XDG_RUNTIME_DIR` | Ordner des Daemon-Sockets `blackup.sock`; ohne die Variable `/run/user/<uid>`, falls brauchbar, sonst der Zustandsordner (siehe unten) |
| `BLACKUP_LOG_LEVEL=debug` | mehr Einzelheiten im Daemon-Log |

**Wo der Socket liegt.** Der Daemon lauscht auf `blackup.sock` in
`$XDG_RUNTIME_DIR`, wenn die Variable gesetzt und absolut ist und auf einen
echten Ordner (kein Symlink) des eigenen Benutzers ohne Rechte für Gruppe und
andere zeigt; sonst in `/run/user/<uid>`, wenn dieser Ordner dieselben
Prüfungen besteht; sonst im Zustandsordner. CLI
und GUI probieren der Reihe nach diesen Socket, den in `/run/user/<uid>`
(gleiche Prüfungen) und den im Zustandsordner und nehmen den ersten, der ein
Socket des eigenen Benutzers ist und antwortet; ein fehlender Socket oder einer
eines anderen Benutzers wird ohne Verbindungsversuch übersprungen. Antwortet keiner, gilt der erste
Socket ("not running"), ausser er existiert, ist aber kein Socket des eigenen
Benutzers: Dann bricht die CLI mit "socket … belongs to another user" oder
"… is not a socket" ab und verbindet sich nie damit. So finden
sich ein Daemon, der ohne `XDG_RUNTIME_DIR` gestartet wurde (etwa per
`sudo -u`, in einem Container oder über einen tmux-Hook), und eine GUI in einer
Desktop-Sitzung, die die Variable hat. Mit `BLACKUP_HOME` gibt es genau einen
Socket, `$BLACKUP_HOME/blackup.sock`: **Daemon, CLI und GUI müssen dasselbe
`BLACKUP_HOME` sehen**, sonst meldet die CLI "blackup daemon is not running",
und die GUI zeigt ein graues Tray-Symbol, obwohl der Daemon läuft.

## 4. Betrieb ohne systemd

In Containern oder auf Systemen ohne systemd-User-Sitzung startest du den
Daemon von Hand oder über einen Anmelde-Hook; `install.sh` lässt die Unit
dann aus und gibt einen Befehl zum Neustart aus. Der Daemon schreibt sein Log
auf die Standardfehlerausgabe.

```bash
mkdir -p ~/.local/state/blackup
nohup setsid ~/.local/bin/blackup daemon >>~/.local/state/blackup/daemon.log 2>&1 &
```

Zweimal starten schadet nicht: Der zweite Daemon findet die Sperre des
ersten (`daemon.lock` im Zustandsordner) und beendet sich mit "another
blackup daemon is already running". Für einen Neustart nach einem Update
zuerst den alten stoppen:

```bash
pkill -u "$(id -u)" -f "^$HOME/.local/bin/blackup daemon"
```

Die GUI kann ihn ebenfalls starten ("blackup starten"); sie schreibt in dasselbe
`~/.local/state/blackup/daemon.log`.

**Start bei der Anmeldung.** Jeder Hook, der einmal pro Sitzung läuft,
taugt: ein Autostart-Eintrag des Desktops, `~/.profile` oder (wie in einem
Container ohne Desktop-Anmeldung) ein tmux-Hook. Beispielskript
`~/.local/bin/blackup-autostart`:

```sh
#!/bin/sh
# Start the blackup daemon unless it already runs.
# Use the same socket folder as the desktop session.
[ -z "$XDG_RUNTIME_DIR" ] && [ -d "/run/user/$(id -u)" ] && export XDG_RUNTIME_DIR="/run/user/$(id -u)"
~/.local/bin/blackup status >/dev/null 2>&1 && exit 0
mkdir -p ~/.local/state/blackup
exec nohup ~/.local/bin/blackup daemon >>"$HOME/.local/state/blackup/daemon.log" 2>&1
```

und in `~/.tmux.conf`: `run-shell -b "$HOME/.local/bin/blackup-autostart"`.

Auf einem systemd-Rechner ohne Linger gibt es `/run/user/<uid>` nur, solange
der Benutzer eine Sitzung hat, und ein Daemon, der dort lauscht, verliert
seinen Socket, wenn logind den Ordner bei der Abmeldung entfernt (die CLI
meldet dann "not running", während der alte Daemon seine Sperre noch hält):
Linger einschalten (`loginctl enable-linger`) oder den Daemon innerhalb der
Sitzung starten.

Das Skript setzt `XDG_RUNTIME_DIR`, damit der Daemon denselben Socket
verwendet wie eine GUI in der Desktop-Sitzung. Nötig ist das nicht mehr (CLI
und GUI finden den Daemon an beiden Orten, [3.3](#33-umgebungsvariablen)),
es schadet aber nicht.

## 5. Fehlersuche

*Schritt für Schritt: [Hier anfangen, wenn etwas nicht stimmt](guide/something-is-wrong.de.md)*

### 5.1 Wo die Logs liegen

| Wie der Daemon läuft | Log |
|---|---|
| systemd-User-Unit | `journalctl --user -u blackup` (`-f` zum Mitlesen, `-b` seit dem Booten) |
| von Hand, oder aus der GUI, wo keine Unit installiert ist | `~/.local/state/blackup/daemon.log` (oder wohin du es umgeleitet hast) |

Die Warnungen von Syncthing selbst stehen im selben Log
(`component=syncthing`). Für mehr Einzelheiten `BLACKUP_LOG_LEVEL=debug`
setzen: mit systemd über `systemctl --user edit blackup` und dort

```ini
[Service]
Environment=BLACKUP_LOG_LEVEL=debug
```

eintragen, danach `systemctl --user restart blackup`.

Erster Blick: `blackup status` (Daemon, Syncthing, jeder Pool, Probleme unter
der Tabelle) und `blackup pool show <pool>` (Mitglieder, Sync-Stand pro
Mitglied, Fehler).

### 5.2 Der Daemon startet nicht oder ist nicht erreichbar

*Schritt für Schritt: [blackup startet nicht](guide/does-not-start.de.md)*

| Meldung | Ursache und Abhilfe |
|---|---|
| `blackup daemon is not running — start it with …` | der Daemon läuft nicht, oder die CLI sucht den Socket an einem anderen Ort (anderes `BLACKUP_HOME`, oder der Daemon läuft unter einem anderen Benutzer; siehe [3.3](#33-umgebungsvariablen)). `systemctl --user status blackup` zeigt, was zutrifft |
| `blackup daemon is still starting, try again in a moment` | Syncthing fährt hoch (bis zu 90 s); warten |
| `cannot run syncthing: … (install Syncthing …)` | Syncthing fehlt oder liegt nicht im `PATH` des Dienstes: installieren oder `syncthing_path` setzen |
| `syncthing v1.… is too old, need v2.x or newer` | Syncthing ≥ 2.0 installieren (die Pakete von Debian und Ubuntu sind 1.x; das apt-Repository von Syncthing oder dessen Release-Binary mit `syncthing_path` verwenden) |
| `another blackup daemon is already running for this BLACKUP_HOME` | ein zweiter Start; nichts zu tun. Läuft er unter systemd und zugleich von Hand: den von Hand gestarteten stoppen |
| `…/config.json: json: unknown field "…"` | ein Tippfehler in `config.json` ([Abschnitt 3](#3-konfiguration)), oder eine ältere Version als die, die sie geschrieben hat: vor der Rückkehr zu einer Version vor v0.6 `blackup update --auto-check on` ausführen oder `update_check` aus der Datei entfernen |
| `default_pool_dir must be an absolute path` (oder `restore_dir`) | einen vollen Pfad angeben, kein `~` |
| `syncthing GUI socket path … is too long` | der Pfad des Zustandsordners ist zu lang für einen Unix-Socket; ein kürzeres `BLACKUP_HOME` verwenden |

Startet der Daemon während einer Installation nicht, bricht `install.sh` mit
"daemon failed to start, see: journalctl --user -u blackup" ab. Die Dateien
sind dann schon installiert: die Ursache beheben und
`systemctl --user restart blackup` ausführen.

### 5.3 Geräte verbinden sich nicht

*Schritt für Schritt: [Geräte finden sich nicht](guide/devices-do-not-connect.de.md)*

- **Port belegt.** blackups Syncthing lauscht standardmässig auf 22000,
  demselben Port wie ein Syncthing, das du vielleicht selbst betreibst.
  Prüfen mit `ss -tulpn | grep 22000` und im Log nach Fehlern beim Lauschen
  suchen. blackup mit `listen_addresses` auf einen anderen Port legen
  ([3.1](#31-einstellungen)). Ohne offenen Port finden sich die Geräte
  trotzdem über Relays, nur langsamer.
- **Firewall.** Für direkte Verbindungen müssen TCP und UDP des Ports auf
  mindestens einer Seite jedes Paars erreichbar sein.
- **Feste Adressen.** Ein Gerät mit fester öffentlicher Adresse (wie ein
  Hub) gibt sie mit `blackup device addresses set tcp://… quic://…` bekannt,
  damit die anderen es auch erreichen, wenn die Discovery versagt;
  `peer_addresses` überschreibt das lokal.
- `blackup stats` zeigt pro Gerät, wann zuletzt Daten flossen;
  `blackup pool pending <pool> --device <device>`, was einem Mitglied noch
  fehlt.

### 5.4 Ein Beitritt bleibt bei "waiting-for-member" oder wird "rejected"

*Schritt für Schritt: [Der Beitritt wird nicht fertig](guide/joining-does-not-finish.de.md)*

Ein Beitritt braucht ein Mitglied, das online ist, einen gültigen aktuellen
Einladungscode und einen offenen Pool. `blackup pool show <pool>` auf dem
beitretenden Gerät erklärt den Stand.

- **waiting-for-member**: Noch war kein Mitglied erreichbar. Ein
  Mitglied online bringen; der Beitritt schliesst sich von selbst ab.
- **rejected**: Ein Mitglied war erreichbar, hat dieses Gerät aber nicht
  aufgenommen. Der Code kann veraltet sein (er wird nach jedem `pool remove`
  erneuert), der Pool geschlossen, oder dieses Gerät ist nach einem
  ungültigen Versuch für 10 Minuten gesperrt. Der Beitritt wird weiter
  angeboten: War der Pool nur geschlossen, öffnet ihn ein Mitglied
  (`blackup pool open <pool>`), und der Beitritt schliesst sich von selbst ab,
  spätestens wenn die 10-Minuten-Sperre vorbei ist. Bei einem veralteten
  Code: auf einem Mitglied den aktuellen holen (`blackup pool invite <pool>`),
  dann auf diesem Gerät `blackup pool leave <pool>` und mit dem neuen Code
  erneut beitreten.
- **sync-waiting** (Status `member`, 0 %) direkt nach dem Beitritt: Dieses
  Gerät wurde aufgenommen, aber die Liste der Pool-Dateien von den anderen
  Mitgliedern ist noch nicht angekommen. Das endet von selbst, sobald die
  Liste ankommt (der Pool zeigt dann syncing), oder sobald ein Mitglied seit
  dem Beitritt 20 s lang über eine Verbindung online war und den Pool geteilt
  hat, ohne eine zu schicken (der Pool ist leer; ein erster Blick lange nach
  dem Beitritt zeigt den Pool daher sofort synchron). Es bleibt, solange kein
  anderes Mitglied online ist. Bis dahin zählt die Sicherung den Pool nicht
  als vollständig.
- `pool "…" is still known here (status: …); run 'blackup pool leave …' first`:
  Dieses Gerät hat noch einen Eintrag für den Pool (zum Beispiel nach einer
  Entfernung); austreten, dann beitreten.

### 5.5 Ein Pool zeigt einen Fehler

*Schritt für Schritt: [Ein Pool zeigt einen Fehler](guide/pool-error.de.md)*

`blackup status`, `pool list` und `pool show` listen Pool-Probleme auf; der
Daemon protokolliert jedes einmal, wenn es auftritt, und einmal, wenn es
verschwindet.

| Was du siehst (Zustand oder Meldung unter "Problems:") | Bedeutung | Was tun |
|---|---|---|
| `cannot read pool ledger; leaving its Syncthing folders as they are: …` oder `stored invite is unreadable; …` (der Pool wird *gehalten*) | die Steuerdaten des Pools (Ledger oder Einladungscode) sind nicht lesbar, oft weil der Steuerordner noch nicht synchronisiert ist. blackup lässt die Syncthing-Ordner des Pools unverändert, bis sie wieder lesbar sind, so geht nichts verloren | meist erledigt es sich, sobald ein Mitglied online ist und der Steuerordner synchronisiert hat. Bleibt es, im Log nach dem Grund schauen |
| `own pool log is missing or behind, appends are refused: …` | die eigene Ledger-Datei dieses Geräts in `pools/<pool-id>/log/<device-id>.jsonl` wurde gelöscht oder gekürzt. blackup schreibt nicht mehr hinein, weil ein neu begonnenes Log die vollständige Kopie auf allen Mitgliedern ersetzen würde | die Datei vom Mitglied mit der vollständigsten Kopie (höchstes `seq` in der letzten Zeile) kopieren, bei gestopptem Daemon, oder den Pool verlassen. Nie eine ältere Sicherung davon verwenden. Hintergrund: [architecture.de.md, Abschnitt 4](architecture.de.md#4-der-beitritt-als-ablauf) |
| `pool paused: …` | der Pool-Ordner überschneidet sich jetzt mit einem anderen Pool oder einem geschützten Ordner (zum Beispiel wurde ein Symlink umgebogen), deshalb hat blackup nur diesen Ordner pausiert | die Überschneidung aufheben; der Ordner läuft von selbst weiter |
| `cannot keep ignored files of "…": …` | ein Ordner wurde auf einem anderen Gerät gelöscht, umbenannt oder verschoben, und die ignorierten Dateien darin lassen sich hier nicht beiseitelegen; der Grund steht dahinter. Der Ordner bleibt, der Rest des Pools synchronisiert weiter | den Grund beheben (meist Rechte oder etwas, das im Ordner eingehängt ist); blackup versucht es alle 10 Minuten wieder. Oder herausnehmen, was du brauchst, und den Ordner hier löschen. Einzelheiten: [Ein gelöschter Ordner bleibt stehen](guide/states-and-messages.de.md#ein-gelöschter-ordner-bleibt-stehen) |
| `"…" was deleted on another device but stays here: …` | Syncthing meldet ignorierte Dateien im Ordner, und blackup findet keine zum Verschieben | aus dem Ordner herausnehmen, was du brauchst, und ihn hier löschen |
| `files that were moved aside are not safe yet: …` | einige davon heissen wie Versionen, weshalb Syncthings Aufräumen sie löschen kann, und liessen sich nicht umbenennen; blackup versucht es alle 10 Minuten wieder | `.stversions/.blackup-ignored` an einen Ort ausserhalb des Pools kopieren |
| Zustand `removed (provisional)` | ein anderes Mitglied hat gemeldet, dass dieses Gerät entfernt wurde; das Pool-Log hat es noch nicht bestätigt, und die Synchronisation bleibt gestoppt | abwarten: Es wird endgültig oder wieder Mitglied, falls die Entfernung gegen eine gleichzeitige Änderung verloren hat. `blackup pool leave <pool>` würde den Pool vergessen, ohne die anderen Mitglieder zu benachrichtigen; die Dateien bleiben |

### 5.6 Konflikte

Haben zwei Geräte dieselbe Datei geändert, bevor sie synchronisiert hatten,
behält blackup beide Versionen. Die neuere ist unter dem Namen der Datei **jetzt
gültig**, die **andere Version** liegt daneben als
`<name>.sync-conflict-<date>-<time>-<device>.<ext>`, bis jemand entscheidet.
blackup löscht sie nie. `<device>` ist das Gerät, dessen Version gültig ist, nicht
das, von dem die andere stammt; die Liste nennt es, solange sich die Datei seither
nicht geändert hat.

```bash
blackup pool conflicts <pool>                  # ein Eintrag pro Datei, mit den Befehlen zum Weitermachen
blackup pool conflicts <pool> resolve          # der Reihe nach durchgehen
blackup pool conflicts <pool> show <version>   # die Unterschiede zwischen beiden Versionen
blackup pool conflicts <pool> resolve <version>... --keep current|copy
blackup pool conflicts <pool> resolve --all --keep current        # jede Datei
blackup pool conflicts <pool> resolve --under github/ --keep copy # jede Datei unter einem Ordner
```

**Der Reihe nach:** Im Terminal zeigt `resolve` ohne weitere Angaben Datei für
Datei und fragt: `k` behält die gültige Version, `o` nimmt die andere (bei mehreren
fragt es, welche), `d` zeigt die Unterschiede, `s` überspringt die Datei, `q`
beendet. Ohne Antwort ändert sich nichts.

**Auf einmal:** `<version>` ist der Pfad der anderen Version, wie ihn die Liste
ausgibt. `--keep current` behält die gültige Version, `--keep copy` setzt die andere
an ihre Stelle. `--all` und `--under` fragen vorher, nennen die Anzahl Dateien und
brauchen ohne Terminal `--yes`; einzeln genannte Versionen werden ohne Rückfrage
entschieden. `--under .` meint jede Datei; liegt unter dem Ordner nichts, gibt
`resolve` `no conflicts below <Ordner>` aus und endet mit 1.

Die nicht verwendete Version wandert nach `.stversions` (die andere Version unter
ihrem eigenen Namen, eine ersetzte Datei unter deren Namen) und bleibt dort, solange
der Pool Versionen behält (standardmässig 7 Tage, siehe `pool set --keep-versions`).
`blackup pool versions <pool> <Datei>` listet sie zusammen mit den eigenen Versionen
der Datei (markiert mit `other version <Name>`); `blackup pool restore` holt eine
solche Version neben die Datei zurück, nie über sie. Ist die Versionsaufbewahrung
auf `off` (`0`) gestellt, wird `.stversions` nie aufgeräumt, die Dateien bleiben
dort, bis du sie selbst entfernst.

`show` gibt die Unterschiede (3 Zeilen Kontext) aus, wenn beide Seiten Textdateien
bis 1 MiB und 50000 Zeilen sind. Es sagt, wenn beide Versionen gleich sind; der
Vergleich sehr grosser Dateien wird nach 5 Sekunden aufgegeben.

**Ergebnis:** `resolve` vergleicht Grösse und Änderungszeit beider Versionen mit der
Liste, die es soeben geholt hat. Jede Zeile lautet `resolved  <version>` oder
`skipped   <version>: <Grund>`, gefolgt von `N resolved, M skipped`; der Exit-Code ist
1, wenn etwas übersprungen wurde, und `--json` gibt das Ergebnis aus. Gründe: Die
Datei hat sich inzwischen geändert (`changed`), die Version gibt es nicht mehr
(`not_found`) oder sie ist keine normale Datei (`not_regular`), ein Sammel-`--keep
copy` traf auf eine Datei mit mehreren anderen Versionen (`ambiguous`), oder ein
Verschieben schlug fehl (`error`). Mehr als 1000 Versionen (oder rund 900 KiB
Anfrage) gehen in mehreren Anfragen hinaus; scheitert eine spätere, steht der Rest
als `skipped: not sent` in der Liste. Syncthings eigene Dateien (zum Beispiel
`.stignore.sync-conflict-…`) werden nie aufgelistet. Du kannst die andere Version
auch von Hand löschen; die Löschung geht an alle Mitglieder. Die GUI zeigt Pools mit
Konflikten orange und meldet neue.

**Git-Repositories in einem Pool** brauchen auf jedem Gerät zwei globale
Git-Einstellungen, sonst schreibt Git `.git/index` ständig neu und die Geräte
erzeugen Konflikte davon: `core.checkStat = minimal` und
`core.trustctime = false`. `blackup device git-settings` zeigt, ob sie gesetzt
sind, `--apply` setzt sie in der globalen Git-Konfiguration deines Benutzers.
blackup setzt sie nie von sich aus.

Überschriebene und gelöschte Dateien sind keine Konflikte: Sie liegen in
`.stversions` (standardmässig 7 Tage, siehe `pool set --keep-versions`) und, mit einer Hub-Sicherung, in den Archiven
([backup.de.md, Abschnitt 6](backup.de.md#6-versionen-und-wiederherstellen)).

### 5.7 GUI

*Schritt für Schritt: [Symbol neben der Uhr und Fenster](guide/tray-and-window.de.md)*

Tray-Symbol unter GNOME, "blackup ist älter als dieses Fenster", ein AppImage, das nicht
startet: [gui.de.md, Fehlersuche](gui.de.md#fehlersuche). Ein graues
Tray-Symbol, obwohl der Daemon läuft, heisst: Die GUI sucht den Socket
anderswo ([3.3](#33-umgebungsvariablen)).

### 5.8 Frühere Versionen

*Schritt für Schritt: [Frühere Versionen fehlen](guide/versions-missing.de.md)*

Durchsehen und Wiederherstellen:
[backup.de.md, Abschnitt 6](backup.de.md#6-versionen-und-wiederherstellen).

Ist die Liste nicht vollständig oder nicht aktuell, schreibt `pool browse` eine
Zeile auf die Fehlerausgabe. Das Fenster sagt dasselbe in einem Hinweis im Tab
"Frühere Versionen"; dessen Titel steht unter der Zeile:

| Zeile | Was tun |
|---|---|
| `no hub is set up, so only what is kept on this device is listed; …`<br>Fenster: "Es ist kein Hub eingerichtet" | den Hub eintragen: `blackup backup remote set <hub>`. Ein Gerät, das ihn noch nie gefragt hat, muss ausserdem berechtigt sein und den Host-Schlüssel des Hubs kennen ([hub.de.md, Abschnitt 8.2](hub.de.md#82-clients-für-wiederherstellungen-berechtigen)) |
| `the hub runs an older blackup and does not list its versions; …`<br>Fenster: "Auf dem Hub läuft ein älteres blackup" | zuerst den Hub aktualisieren ([hub.de.md, Abschnitt 5](hub.de.md#5-blackup-und-syncthing-aktualisieren)) |
| `the hub does not answer; …` oder `the hub gave no answer in time; …`<br>Fenster: "Der Hub ist nicht erreichbar", "Der Hub hat zu lange nicht geantwortet" | später nochmals versuchen; eine früher geholte Liste bleibt nutzbar. Hat es noch nie geklappt: dieses Gerät berechtigen und den Host-Schlüssel des Hubs bestätigen ([hub.de.md, Abschnitt 8.2](hub.de.md#82-clients-für-wiederherstellungen-berechtigen)) |
| `the hub's list is too large to fetch; …`<br>Fenster: "Die Liste des Hubs ist zu gross", "Die neue Liste des Hubs ist zu gross, um sie zu holen" | einzelne Pfade mit `blackup pool versions <pool> <path>` abfragen |
| `the hub refused to send its list; …`<br>Fenster: "Der Hub hat seine Liste nicht geschickt", "Der Hub hat seine neue Liste nicht geschickt" | so meldet sich auch ein ausgelasteter Hub: nach einer Minute nochmals versuchen. Bleibt die Meldung, ins [Log](#51-wo-die-logs-liegen) schauen, hier und auf dem Hub |
| `the hub's list cannot be read; …`<br>Fenster: "Die Liste des Hubs ist nicht lesbar", "Die neue Liste des Hubs ist nicht lesbar" | dieses Gerät und den Hub auf denselben Release bringen |
| `the list is incomplete, more versions may exist; …`<br>Fenster: "Diese Liste ist nicht vollständig" | zu einer Sicherung fehlt die Dateiliste oder etwas in `.stversions` des Pools lässt sich nicht lesen. Kurz nach einem Update oder Neustart des sichernden Geräts ist die Meldung normal: Die Liste wird zuerst mit dem Repository verglichen, sobald keine Sicherung läuft. Scheitert das (im Log steht `cannot list the archives for the catalogue`), holt es die nächste Sicherung nach. Sonst auf dem Gerät, das sichert: `blackup backup reindex <pool>`; `blackup pool versions <pool> .` nennt die betroffenen Sicherungen ("not in the local index"). Bleibt die Meldung danach, die Rechte in `.stversions` prüfen. Auf einem Client: auf dem Hub ebenso vorgehen und auch `.stversions` auf diesem Gerät prüfen |
| `some paths are too long to be listed; the backup has them`<br>Fenster: "Diese Liste ist nicht vollständig" | ein Pfad oder Link-Ziel liegt über den Obergrenzen ([backup.de.md](backup.de.md)); im Log des sichernden Geräts steht `files are missing in the catalogue`. Verloren ist nichts, aber auch die Wiederherstellung von blackup schreibt solche Pfade nicht: Nur `borg` selbst holt sie heraus (`blackup backup env <pool>` zeigt, wie man es auf das Repository richtet, siehe [backup.de.md](backup.de.md)). Damit er aufgelistet wird, den Pfad kürzen; hat keine Sicherung mehr den langen, hebt `blackup backup reindex <pool>` den Hinweis auf |

`error: the running daemon is older; restart it`: Das Programm `blackup` wurde
ersetzt, aber der Daemon läuft noch mit dem alten. `systemctl --user restart
blackup`.

**Dateien** (im Zustandsordner, `~/.local/state/blackup/` oder
`$BLACKUP_HOME`):

| Ort | Inhalt |
|---|---|
| `catalogue/<pool-id>.json` | auf einem Client: die Kopie der Liste früherer Versionen vom Hub |
| `backup/catalogue/<pool-id>.cat` | auf dem Gerät, das sichert: die zusammengeführte Liste all seiner Sicherungen |

Beide enthalten Namen, Grössen und Zeiten, auch von gelöschten Dateien, aber
keine Inhalte, und wachsen mit der Zahl der unterschiedlichen Dateiversionen.
Beide darfst du bei gestopptem Daemon löschen: Die Kopie wird beim nächsten
`pool browse` neu geholt (dafür braucht es den Hub), der Katalog aus dem
Archivindex neu gebaut (er gilt als unvollständig, bis er kurz nach dem Start mit
dem Repository verglichen ist).
Die Kopie wird auch gelöscht, wenn sich die Hub-Einstellung ändert oder du den
Pool verlässt.

In einem Pool-Ordner sind `.stversions/.blackup-restore-*` die Arbeitsordner
einer laufenden Wiederherstellung mit `--beside`. blackup entfernt sie selbst;
was nach einem Absturz liegen bleibt, verschwindet beim nächsten Start des
Daemons. In `.stversions/.blackup-ignored` liegen ignorierte Dateien, deren
Ordner auf einem anderen Gerät gelöscht wurde. Lass ihn in Ruhe: Vielleicht gibt
es sie nur dort, und blackup löscht sie nach der Frist von `--keep-versions` des
Pools, oder nach 7 Tagen, wenn diese aus ist
([Dateien, die nicht synchronisiert werden](guide/ignored-files.de.md#wo-die-dateien-sind-und-wie-lange)).

## 6. Pausieren

```bash
blackup pause                  # bis du fortsetzt
blackup pause --for 1h         # für eine Weile: 90m, 1h30m, 8h
blackup pause --until 06:00    # bis zu dieser Ortszeit, der nächsten
blackup resume
```

Eine Pause hält das Synchronisieren auf **diesem Gerät** an: alle Pools, beide
Richtungen. blackup beendet sein Syncthing ganz und startet es beim Fortsetzen
oder nach Ablauf der Zeit wieder. Die Dateien bleiben benutzbar; was sich
dazwischen hier oder anderswo geändert hat, wird danach synchronisiert wie nach
einer Zeit ohne Verbindung, und eine auf zwei Geräten geänderte Datei wird wie
üblich zum [Konflikt](#56-konflikte).

```
$ blackup pause --for 1h
Paused until 14:30.
Resume with: blackup resume

$ blackup status
Paused until 14:30.
Resume with: blackup resume

Device:    desktop (…)
Version:   blackup v0.8.0
Syncthing: v2.2.0 stopped while paused

NAME      STATUS  STATE   MEMBERS  ONLINE  SYNCED  UP-TO-DATE  PATH
Projects  member  paused  2        0       -       -           /home/you/projects
```

(Beispiel.) Während der Pause hört dieses Gerät niemanden: `ONLINE` ist 0,
`SYNCED` und `UP-TO-DATE` sind `-`, und `pool show` zeigt beim Sync-Stand der
anderen `?`. Mit `--json` stehen dort Nullen; `state` sagt, dass die Werte nicht
bekannt sind. Konflikte werden erst nach dem Fortsetzen wieder gezählt.

`--for` und `--until` schliessen sich aus. Ein zweites `pause` ersetzt das Ende,
`resume` ohne Pause tut nichts, und `--json` gibt `paused`, `paused_since` und
`paused_until` aus. Die Pause übersteht einen Neustart des Daemons oder des
Rechners und ein Update. Ein Ende, das verstrich, während der Rechner aus war
oder schlief, wirkt innert einer Minute nach dem nächsten Start oder Aufwachen.

Die Pause ist zum Akkusparen gedacht, etwa unterwegs: Gemessen auf einem
ruhenden Rechner mit einem synchronen Pool von 20'000 Dateien fallen bei blackup
und Syncthing zusammen fast die ganze CPU-Zeit (98 %) und fast alle Weckvorgänge
(99 %) weg. Die Akkulaufzeit selbst wurde nicht gemessen.

### 6.1 Was während der Pause abgelehnt wird

Alles, was die anderen Geräte braucht: `pool create`, `join`, `invite`, `open`,
`close`, `leave`, `remove` und `pending`, die Wahl einer Konfliktversion
(`pool conflicts … resolve`), `device name <name>` und `device addresses
set|clear`, `notify stale` sowie `backup run`. Sie enden mit Status 2 und

```
error: syncing is paused on this device; resume it first
```

Lesen (`status`, `pool list`, `show`, `history`, `events`, `conflicts`,
`stats`), `pool versions`, `pool browse`, `pool restore`, `pool set`, die Ausschlussliste und
die übrigen Einstellungen der Benachrichtigungen gehen weiter. Neue Ausschlüsse gelten,
bevor Syncthing wieder scannt; war die `.stignore` im Pool-Ordner nicht die von
blackup geschriebene Liste, wird sie vorher nach `ignore-backups/` im
State-Ordner kopiert. Lässt sich die Liste dort nicht schreiben, sagt es der
Befehl: Sie ist dann gespeichert, gilt aber noch nicht. Die Ursache vor dem
Fortsetzen beheben.

### 6.2 Was weiterläuft

Alarme und Erinnerungen, die Prüfung des freien Platzes, der Kuma-Push, die
Update-Prüfung und eine Borg-Sicherung, die schon läuft.

- **Sicherungen warten.** Während der Pause beginnt keine neue Sicherung dieses
  Geräts, weil blackup dann keine Änderungen sieht. `backup status` sagt
  "syncing is paused"; fällige Sicherungen folgen nach dem Fortsetzen. Das Warten
  löst keinen Alarm "backup is failing" aus; ein vorher ausgelöster bleibt.
- **Vergessene Pause.** Nach 24 Stunden entsteht ein gewöhnlicher Alarm,
  `Syncing on <device> has been paused for over 24 hours`. Er geht über die auf
  diesem Gerät eingerichteten Kanäle (Kuma meldet "down"), steht in
  `blackup status` und löst sich auf, sobald Syncthing nach dem Fortsetzen
  wieder läuft.
- **"Nicht gesehen"-Hinweise**
  ([backup.de.md, Abschnitt 5](backup.de.md#5-benachrichtigungen)) bleiben
  während der Pause, bis Syncthing wieder läuft und 10 Minuten danach, wie sie
  sind.

Die anderen Geräte sehen dieses als offline; von der Pause erfahren sie nichts.
Ein **Hub** wird nur auf seiner eigenen Kommandozeile pausiert
([hub.de.md, Abschnitt 6](hub.de.md#den-hub-pausieren)).

### 6.3 Fortsetzen

`blackup resume` wartet bis zu 10 s auf Syncthing. Die Antwort ist `Resumed.`,
oder `Resumed. Syncthing is still starting, see: blackup status`, oder

```
Resumed, but Syncthing did not start: syncthing keeps exiting (last error: exit status 1)
blackup keeps trying, see: blackup status
```

(Ebenso hängt `pause` "Syncthing is still stopping." an, wenn es länger dauert.)

### 6.4 Wenn Syncthing nicht wieder startet

Der Daemon läuft weiter und versucht es alle 30 s erneut. `status` zeigt
Syncthing als nicht laufend mit dem Grund, Pools zeigen `unknown`, und der
Gesamtzustand in der GUI ist ein Problem. Die Aktionen aus 6.1 werden mit
`Syncthing does not start: <Grund>` abgelehnt (solange es noch startet:
`Syncthing is still starting, try again shortly`). Ins
[Log](#51-wo-die-logs-liegen) schauen und die Ursache beheben; mehr ist nicht
nötig. `blackup pause` beendet die Versuche.

Nach 10 Minuten ohne Syncthing entsteht ein Alarm,
`Syncing on <device> has not started again after a pause`. Er geht dieselben Wege wie der für eine vergessene
Pause, nennt keinen Grund und löst sich auf, wenn Syncthing läuft; erneutes
Pausieren löst ihn nicht auf.

### 6.5 Nach einem Neustart während der Pause

Der Daemon startet ohne Syncthing und antwortet sofort. Syncthing wird erst
gestartet, und seine Geräte-Identität geprüft, wenn die Pause endet.

### 6.6 Zurück zu einer Version ohne Pause

Versionen vor v0.7.0 wissen nichts von der Pause und synchronisieren einfach.
Zwei Dinge blieben zurück, deshalb **zuerst fortsetzen**, solange die neuere
Version noch installiert ist:

```bash
blackup resume                 # läuft der Daemon nicht, etwa nach einem Absturz: zuerst starten
blackup notify status          # warten, bis die Pausen-Alarme weg sind (innert einer Minute)
```

- Die gespeicherte Pause (`pause.json` im State-Ordner) bleibt, und das nächste
  Update auf v0.7.0 oder neuer würde das Gerät wieder pausieren.
- Einen ausgelösten Alarm "paused for over 24 hours" oder "not started again after
  a pause" löst die ältere Version nie auf; man kann ihn nur als gelesen
  markieren.

Schon zurückgegangen? `blackup notify ack <id>` für den Alarm, und
`~/.local/state/blackup/pause.json` vor dem nächsten Update löschen.

## 7. Deinstallieren

**Zuerst die Pools verlassen**, damit die anderen Mitglieder nicht weiter auf
dieses Gerät warten: `blackup pool leave <pool>` für jeden Pool, und den
Daemon laufen lassen, bis `blackup pool list` sie nicht mehr zeigt (ein
Austritt ist fertig, sobald ein Mitglied ihn gesehen hat). Sonst das Gerät
später auf einem Mitglied mit `blackup pool remove <pool> <device>`
entfernen. Darf dieses Gerät über einen Hub wiederherstellen, das auf der
Hub-Seite zurücknehmen
(`scripts/hub/allow-restore.sh <hub> --client <client> --remove`, siehe
[hub.de.md, Abschnitt 8.4](hub.de.md#84-zugriff-entziehen)).

**Programme und Unit.** Zuerst die GUI beenden (Tray-Menü), dann:

```bash
systemctl --user disable --now blackup
rm -f ~/.local/bin/blackup ~/.local/bin/blackup-gui \
  ~/.config/systemd/user/blackup.service \
  ~/.local/share/applications/blackup-gui.desktop \
  ~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png \
  ~/.config/autostart/blackup-gui.desktop
systemctl --user daemon-reload
```

Das sind die Standardorte (XDG-Ordner wie in [1.1](#11-mit-installsh)). Ohne
systemd den Daemon stattdessen mit `pkill` stoppen (Abschnitt 4) und den
Anmelde-Hook entfernen. `make uninstall` erfasst nur das Daemon-Binary und
die Unit.

**blackups eigener Zustand** (optional, für einen Neuanfang):

```bash
rm -rf ~/.config/blackup ~/.local/state/blackup      # or: rm -rf "$BLACKUP_HOME"
rm -f ~/.ssh/blackup_restore ~/.ssh/blackup_restore.pub
```

Das löscht die Einstellungen (samt `gui.json`), das `gui-state.json` der
GUI, Verlauf und Statistik sowie blackups Syncthing-Instanz mit ihrer
Identität: Installierst du neu, hat das Gerät eine neue Geräte-ID und muss
seinen Pools mit einem frischen Code erneut beitreten.

**Was in jedem Fall bleibt:** die Pool-Ordner mit ihren Dateien (samt
`.stversions` und Konfliktkopien), wiederhergestellte Dateien in
`~/blackup-restore` und Syncthing selbst, falls du es aus deiner Distribution
installiert hast.
