# blackup GUI

> **Hinweis:** Dies ist die deutsche Übersetzung von [gui.md](gui.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

Die GUI zeigt, ob deine Pools synchron sind, und lässt dich Pools ohne
Kommandozeile erstellen und ihnen beitreten. Sie ist ein Client des lokalen
`blackup daemon`, genau wie die CLI: Alles, was sie kann, kann auch die CLI,
und der Daemon prüft jede Eingabe.

## Installieren und aktualisieren

Auf jedem Gerät, nacheinander:

    scripts/install.sh                 # latest release, daemon + GUI
    scripts/install.sh --version v0.5.2

| Option | Wirkung |
|---|---|
| `--version vX.Y.Z` | dieses Release statt des neuesten installieren |
| `--no-gui` | nur Daemon und CLI (Client ohne Bildschirm) |
| `--no-service` | die systemd-User-Unit und den laufenden Daemon nicht anfassen |
| `--from DIR` | die Release-Dateien (samt `SHA256SUMS`) aus DIR nehmen statt sie herunterzuladen, z. B. offline |
| `--prefix DIR` | unter DIR statt `~/.local` installieren; eine Testinstallation: Menüeintrag und Symbol landen unter `DIR/share`, Unit und Daemon bleiben unberührt |

Der Hub wird mit `scripts/hub/setup.sh` installiert und aktualisiert, nie mit
`install.sh` (siehe [hub.de.md](hub.de.md)).

Das Skript lädt das Release mit `gh` herunter (`gh` muss
angemeldet sein; mit `--from` nicht nötig), prüft jede Datei
gegen `SHA256SUMS` (das schützt vor beschädigten oder unvollständigen
Downloads, nicht vor einem kompromittierten Release, da die Prüfsummen aus
demselben Release stammen) und installiert nach `~/.local`. Es braucht kein
root.

| Datei | Was |
|---|---|
| `~/.local/bin/blackup` | Daemon und CLI |
| `~/.local/bin/blackup-gui` | die GUI (ein AppImage: eine Datei, kein root nötig) |
| `~/.local/share/applications/blackup-gui.desktop` | Menüeintrag "blackup" |
| `~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png` | Symbol des Menüeintrags |
| `~/.config/systemd/user/blackup.service` | Daemon-Unit (nur dort, wo systemd läuft) |

Wo eine systemd-User-Session läuft, schreibt das Skript die Unit, aktiviert
sie bei der ersten Installation (ein Update lässt eine von dir deaktivierte
Unit deaktiviert) und startet den Daemon neu (schlägt das fehl, verweist es auf
`journalctl --user -u blackup`). Ohne eine solche Session (zum Beispiel in
einem Container) gibt es einen Befehl aus, mit dem du den Daemon von Hand neu
startest; "Start daemon" in der GUI macht dasselbe.

**Aktualisieren** heisst, das Skript erneut auszuführen. Es ersetzt jede
Datei atomar (ein laufender Daemon behält das alte Binary bis zu seinem
Neustart), schreibt die Unit neu und startet den Daemon neu. Geräte dürfen
eine Weile unterschiedliche Versionen betreiben. Eine GUI, die neuer ist als
ihr Daemon, meldet "The daemon is too old for this GUI", statt zu scheitern.
Die Reihenfolge (zuerst der Hub, dann die Clients), der Betrieb ohne systemd
und das Deinstallieren stehen in [operation.de.md](operation.de.md).

Ohne FUSE (zum Beispiel in einem Container) startet der Menüeintrag das
AppImage mit `APPIMAGE_EXTRACT_AND_RUN=1`; es entpackt sich dann bei jedem
Start in einen temporären Ordner, was einige Sekunden dauert.

## Tray

Das Tray-Symbol hat vier Zustände:

| Symbol | Bedeutung |
|---|---|
| grün | alles synchron |
| blau | mindestens ein Pool überträgt gerade |
| orange | braucht Aufmerksamkeit: ein nicht quittierter Alarm, eine auf zwei Geräten geänderte Datei, ein Ordnerfehler oder ein Pool, der dieses Gerät nicht aufgenommen hat |
| grau | der Daemon läuft nicht |

Der Tooltip listet die Probleme. Das Menü öffnet das Fenster, springt zu
einem Pool, startet den Daemon (wenn er aus ist) und beendet die GUI. Das
Schliessen des Fensters versteckt es nur.

Neue Alarme und neue Konflikte (pro Datei) erscheinen als Desktop-Benachrichtigungen,
jeweils einmal. Einladungscodes erscheinen nie in Benachrichtigungen.

## Fenster

- **Übersicht:** Gesamtzustand, Probleme, alle Pools mit Zustand und
  Mitgliedern.
- **Pool:** Ordner, Mitglieder mit ihrem Sync-Stand ("Up to date" oder wie
  viel fehlt), zuletzt gesehen, Konflikte, "Invite a device".
- **Pool erstellen:** Name und Ordner; danach wird der Einladungscode
  angezeigt.
- **Pool beitreten:** den Einladungscode einfügen; Zielordner und lokaler
  Name sind optional.
- **Einladen:** zeigt den Code. "Copy code" legt ihn in die Zwischenablage
  und leert diese nach 60 Sekunden wieder, wenn sie noch den Code enthält.

### Pool-Einstellungen

Erreichbar von der Pool-Seite ("Settings").

- **Ignorierte Dateien und Ordner:** ein Syncthing-Ignore-Muster pro Zeile
  (zum Beispiel `node_modules` oder `*.tmp`). Ignorierte Dateien werden weder
  gesendet noch empfangen.
- **Lokale Versionen behalten:** wie viele Tage ersetzte und gelöschte
  Dateien im lokalen Versionsspeicher bleiben.
- **Neue Mitglieder:** den Pool öffnen oder schliessen. Ein geschlossener
  Pool weist neue Geräte auch mit gültigem Einladungscode ab.
- **Mitglieder:** ein anderes Mitglied entfernen (seine Dateien bleiben auf
  diesem Gerät).
- **Pool verlassen:** dieses Gerät hört auf, den Pool zu synchronisieren; der
  Ordner und seine Dateien bleiben hier, und auf anderen Geräten wird nichts
  gelöscht.

### Aktivität

Erreichbar von der Pool-Seite ("Activity"), mit vier Tabs.

- **Änderungen:** der Verlauf des Pools, filterbar nach Pfadpräfix und Gerät.
- **Wartend:** was ein Mitglied noch braucht (Einträge und Bytes), pro
  Mitglied.
- **Statistik:** Änderungen pro Tag der letzten 7 Tage, aufgeteilt in lokale
  Änderungen und Änderungen von anderen.
- **Pool-Ereignisse:** das Ereignisprotokoll des Pools, einschliesslich
  Ereignissen, die keine Wirkung hatten, und warum.

### Konflikte

Die Pool-Seite hat einen Eintrag pro Datei, die auf zwei Geräten gleichzeitig
geändert wurde. Er zeigt die Version, die **jetzt gültig** ist (mit dem Gerät, von
dem sie stammt, solange das sicher ist), und die **andere Version**, je mit Datum
und Grösse. Eine Datei kann mehrere andere Versionen haben, etwa wenn drei Geräte
sie geändert haben. Um eine Version zu wählen, braucht es blackup 0.5 oder neuer auf
diesem Gerät.

- **Die gültige behalten:** Die Datei bleibt, wie sie ist, die anderen Versionen
  werden weggelegt.
- **Version vom … verwenden:** Diese Version tritt an die Stelle der Datei, die
  bisher gültige und allfällige weitere werden weggelegt.
- **Auf einem Gerät gelöscht, auf einem anderen geändert:** "Gelöscht lassen" oder
  "Version vom … zurückholen".
- **Unterschiede anzeigen:** bei Textdateien die Zeilen, die sich unterscheiden. Es
  sagt auch, wenn beide Versionen gleich sind. Binärdateien und Dateien über 1 MiB
  oder 50 000 Zeilen zeigen keine Unterschiede.
- **Mehrere Dateien auf einmal:** "Bei allen die gültige behalten" betrifft die
  Dateien, die der Ordnerfilter zeigt (er passt auf den Pfadanfang), nie
  ausgeblendete. Für ausgewählte Dateien lässt sich auch die andere Version
  verwenden; Dateien mit mehreren anderen Versionen sind davon ausgenommen.
- **Gits eigene Dateien:** Bei `.git/index` wird empfohlen, die gültige zu behalten.
  Für andere Dateien unter `.git` gibt es keine Empfehlung, weil eine falsche Wahl
  Commits unsichtbar machen kann; die Aktionen für mehrere Dateien lassen sie aus.
  Fehlen die Git-Einstellungen, die die meisten dieser Konflikte verhindern, setzt
  ein Knopf sie auf diesem Gerät (siehe [operation.de.md](operation.de.md) §5.6).
- **Nichts geschieht ohne Bestätigung**, die in einem Satz sagt, was sich ändert.
  Danach steht dort, bei wie vielen Dateien es erledigt ist. Eine Datei, bei der es
  nicht ging, bleibt mit dem Grund in der Liste (zum Beispiel seit dem Auflisten
  geändert).
- **Was du nicht verwendest, bleibt erhalten:** im Ordner `.stversions` des Pools,
  solange der Pool Versionen behält (Standard 7 Tage). Unten unter "Versionen und
  Wiederherstellen" steht es bei der Datei; eine dort abgelegte andere Version ist
  mit "andere Version …" markiert und kommt neben der Datei zurück.
- **Nicht aufgelistet:** Versionen von Syncthings eigenen Dateien (etwa
  `.stignore.sync-conflict-…`) und Dateien, die Syncthing noch herunterlädt.

### Versionen und Wiederherstellen

Listet frühere Versionen einer Datei oder eines Ordners (ein leerer Pfad
bedeutet den ganzen Pool), von diesem Gerät und vom Hub. Wenn der Hub gefragt
wird, kann das eine Weile dauern. "Restore" schreibt eine Version in einen
neuen Ordner (nichts wird überschrieben) oder, nach einer Bestätigung, an
Ort und Stelle. An Ort und Stelle behält blackup zuerst den aktuellen Stand
als frühere Version "auf diesem Gerät" (eine `local:`-Version im Ordner
`.stversions` des Pools, so lange, wie der Pool lokale Versionen behält), er
lässt sich also wiederherstellen. Das Ergebnis zeigt die wiederhergestellten
Dateien, Ordner und die Grösse sowie das, was übersprungen wurde.

### Datenverkehr

Empfangene und gesendete Bytes pro Gerät: heute, die letzten 7 Tage und
insgesamt.

### Sicherung

- **Sicherungen dieses Geräts:** Zustand, letzte Sicherung und Anzahl der
  Archive. Diese werden auf dem Gerät mit `blackup backup` geändert.
- **Sicherungen auf dem Hub:** dasselbe für die Borg-Sicherungen des Hubs.
  Die Einstellungen des Hubs lassen sich hier innerhalb der Grenzen ändern,
  die der Hub erlaubt: Wartezeit nach der letzten Änderung, längstes
  Intervall, wie viele tägliche, wöchentliche und monatliche Sicherungen
  behalten werden, und der Schwund-Schutz. Jedes Feld zeigt das erlaubte
  Minimum oder Maximum, und Werte ausserhalb werden abgewiesen, bevor etwas
  gesendet wird. Die Grenzen selbst lassen sich nur auf dem Hub ändern
  (`blackup backup remote-settings allow`). Ohne Hub-Zugang verweist die
  Ansicht auf die Ansicht "Gerät".

### Benachrichtigungen

- **Aktive Alarme:** einen Alarm oder alle quittieren. Alarme des Hubs
  werden ebenfalls aufgelistet, mit "hub" markiert.
- **Verlauf:** gelöste und quittierte Alarme.
- **Kanäle:** ntfy, E-Mail und der Kuma-Push-Monitor, jeweils mit ihren
  Einstellungen und einem Knopf "Send test", dazu die allgemeinen
  Einstellungen (wann ein Alarm ausgelöst wird, die Warnschwelle für den
  Speicherplatz, das Erinnerungsintervall). Geheimnisse liegen in Dateien auf
  der Platte. Felder, die ein Geheimnis halten, bleiben leer und behalten
  ihren Wert, wenn sie leer gelassen werden.

### Gerät

- **Gerätename:** benennt dieses Gerät in allen Pools um. Solange der
  Steuerordner eines Pools noch nicht synchronisiert ist, lehnt der Daemon
  ab, und das Fenster zeigt dessen Text.
- **Feste Adressen:** eine pro Zeile, für ein Gerät, das andere nicht von
  selbst finden (zum Beispiel ein Server mit fester IP). Das Fenster zeigt
  pro Pool, ob die Adressen schon bekannt gemacht sind.
- **Hub-Zugang:** das SSH-Ziel des Hubs eingeben und "Set up" drücken. Das
  Fenster zeigt dann den Wiederherstellungs-Schlüssel und die Zeile für die
  `authorized_keys` des Hubs, jeweils mit einem Kopierknopf. Die Zeile fügst
  du auf dem Hub mit `scripts/hub/allow-restore.sh` hinzu (docs/hub.md,
  Abschnitt 8.2). "Remove hub access" fragt nach einer Bestätigung und
  verhindert nur, dass dieses Gerät den Hub fragt.

### Updates

Gibt es ein neueres Release, steht in der Übersicht "Version … ist verfügbar", und es
kommt eine Benachrichtigung pro Version. **Jetzt aktualisieren** lädt es herunter, prüft
es, ersetzt Daemon und GUI und startet den Daemon neu; der Fortschritt wird angezeigt,
und das Schliessen des Fensters hält das Update nicht an. Läuft die neue Version nicht,
kommt die alte zurück, und der Grund steht da. Deine Dateien bleiben unberührt. Danach
startet **Fenster neu starten** die neue GUI; von selbst startet sie nie neu.

Unter "Einstellungen" stehen **Jetzt prüfen** und der Schalter für die tägliche Prüfung.
Sie fragt GitHub nach dem neuesten Release und sendet nichts über das Gerät. Eine
Installation, die anders gepflegt wird (der Hub), zeigt statt des Knopfs, wie. Ein Gerät
mit Hub-Zugriff zeigt unter "Dieses Gerät" auch die Version des Hubs und wie ein
älterer Hub aktualisiert wird. Details und Kommandozeile: [operation.de.md](operation.de.md) §2.1. Braucht blackup 0.6 auf
diesem Gerät.

### GUI-Einstellungen und Sprache

- **Sprache:** "System language" oder eine der mitgelieferten Sprachen. Die
  Änderung wirkt sofort, wird in `gui.json` gespeichert und ändert auch das
  Tray-Menü.
- **blackup-Programm:** absoluter Pfad des `blackup`-Binaries, das die GUI
  startet und mit dem sie spricht.
- **Autostart und Benachrichtigungen:** mit dem Desktop starten (nur Tray),
  und Desktop-Benachrichtigungen für neue Alarme und neue Konflikte. Sie
  wirken, sobald gespeichert wird.
- **Versionen:** die GUI, der Daemon und die API-Stufe (ein Strich, solange
  der Daemon nicht läuft).

Läuft der Daemon nicht, bietet ein Banner "Start daemon" an: Mit einer
systemd-User-Unit führt die GUI `systemctl --user start blackup` aus,
andernfalls startet sie `blackup daemon` im Hintergrund (Log in
`~/.local/state/blackup/daemon.log`). Wo ein systemd-User-Manager läuft,
bekommt dieser Daemon einen eigenen Scope (`systemd-run --user --scope`) und
läuft weiter, wenn die GUI beendet wird oder der Desktop den Dienst der GUI
stoppt; ohne systemd (im Container) ist er ein abgelöster Prozess in einer
eigenen Session. Der Programmpfad lässt sich im Banner ändern.

## Mit dem Desktop starten

Beim ersten Start legt die GUI `~/.config/autostart/blackup-gui.desktop` an,
das sie bei der Anmeldung nur mit dem Tray-Symbol startet (`--hidden`).

## Sprache

Die GUI folgt der Systemsprache (Englisch und Deutsch sind enthalten) und
fällt auf Englisch zurück. Meldungen, die vom Daemon kommen, bleiben
englisch, wie in der CLI.

## Dateien

| Datei | Inhalt |
|---|---|
| `~/.config/blackup/gui.json` | GUI-Einstellungen (Programmpfad, Autostart, Benachrichtigungen, Sprache) |
| `~/.local/state/blackup/gui-state.json` | welche Alarme und Konflikte schon gemeldet wurden |

Ist `BLACKUP_HOME` gesetzt (Testinstanzen), liegen beide Dateien und der
Autostart-Eintrag stattdessen unter `$BLACKUP_HOME/gui/`.

## Desktop-Ende-zu-Ende-Suite

`make gui-desktop-e2e` testet das gepackte AppImage auf einem virtuellen
Desktop gegen echte Daemons und einen echten Hub. Das ist Material für
Entwickler und steht in [development.de.md](development.de.md):
Voraussetzungen, wie das AppImage aus der CI geholt wird, Variablen,
Szenarien, Ergebnisse und Grenzen.

## Fehlersuche

- **Kein Tray-Symbol unter GNOME:** GNOME braucht die Erweiterung "AppIndicator and KStatusNotifierItem
  Support". KDE Plasma und XFCE zeigen es von Haus aus.
- **"The daemon is too old":** den Daemon auf diesem Gerät mit
  `scripts/install.sh` aktualisieren.
- **Das AppImage startet nicht:** in einem Terminal ausführen, um den Fehler
  zu sehen; in Containern `APPIMAGE_EXTRACT_AND_RUN=1 ~/.local/bin/blackup-gui` versuchen.
- **Graues Tray-Symbol, obwohl der Daemon läuft:** Die GUI findet den Socket
  `blackup.sock` des Daemons in `$XDG_RUNTIME_DIR`, `/run/user/<uid>` oder im
  Zustandsordner, je nachdem, wo er antwortet ([operation.de.md, 3.3](operation.de.md#33-umgebungsvariablen));
  ist `BLACKUP_HOME` gesetzt, nur in diesem Ordner. GUI und Daemon unter
  demselben Benutzer mit demselben `BLACKUP_HOME` starten.

Probleme mit dem Daemon oder mit dem Synchronisieren selbst (Logs, ein Daemon,
der nicht startet, Konflikte, ein angehaltener Pool) und das Entfernen von
blackup stehen in [operation.de.md](operation.de.md).
