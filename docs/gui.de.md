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
    scripts/install.sh --version v0.7.0

| Option | Wirkung |
|---|---|
| `--version vX.Y.Z` | dieses Release statt des neuesten installieren |
| `--no-gui` | nur Daemon und CLI (Client ohne Bildschirm) |
| `--no-service` | die systemd-User-Unit und den laufenden Daemon nicht anfassen |
| `--from DIR` | die Release-Dateien (samt `SHA256SUMS`) aus DIR nehmen statt sie herunterzuladen, z. B. offline |
| `--prefix DIR` | unter DIR statt `~/.local` installieren; eine Testinstallation: Menüeintrag und Symbol landen unter `DIR/share`, Unit und Daemon bleiben unberührt |

Der Hub wird mit `scripts/hub/setup.sh` installiert und aktualisiert, nie mit
`install.sh` (siehe [hub.de.md](hub.de.md)).

Das Skript lädt das Release mit `curl` herunter (ohne
Anmeldung; mit `--from` entfällt das), prüft jede Datei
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
startest; "blackup starten" in der GUI macht dasselbe.

**Aktualisieren** heisst, das Skript erneut auszuführen. Es ersetzt jede
Datei atomar (ein laufender Daemon behält das alte Binary bis zu seinem
Neustart), schreibt die Unit neu und startet den Daemon neu. Geräte dürfen
eine Weile unterschiedliche Versionen betreiben. Eine GUI, die neuer ist als
ihr Daemon, meldet "blackup ist älter als dieses Fenster", statt zu scheitern.
Die Reihenfolge (zuerst der Hub, dann die Clients), der Betrieb ohne systemd
und das Deinstallieren stehen in [operation.de.md](operation.de.md).

Ohne FUSE (zum Beispiel in einem Container) startet der Menüeintrag das
AppImage mit `APPIMAGE_EXTRACT_AND_RUN=1`; es entpackt sich dann bei jedem
Start in einen temporären Ordner, was einige Sekunden dauert.

## Tray

Das Tray-Symbol ist das b des Logos; die Farbe seines Cursors zeigt den Zustand:

| Symbol | Bedeutung |
|---|---|
| grün | alles in Ordnung |
| blau | mindestens ein Pool überträgt, oder die Synchronisation läuft nach einer Pause wieder an |
| orange | etwas braucht dich: ein nicht quittierter Alarm dieses Geräts oder des Hubs, eine auf zwei Geräten geänderte Datei, ein Ordnerfehler, ein Pool, der dieses Gerät nicht aufgenommen oder vielleicht entfernt hat, oder eine Synchronisation, die nach einer Pause nicht wieder angelaufen ist |
| grau | pausiert, blackup läuft nicht, oder sein Zustand ist noch nicht bekannt |

Der Tooltip listet die Probleme. Das Menü sagt in der ersten Zeile, wie es steht:
"Läuft nicht", wenn blackup nicht läuft, sonst dieselben Worte wie die Übersicht.
Ausserdem öffnet es das Fenster, springt zu einem Pool, pausiert und setzt fort,
startet blackup (wenn es nicht läuft) und beendet die GUI. Das Schliessen des Fensters versteckt es nur.

Neue Alarme und neue Konflikte (pro Datei) erscheinen als Desktop-Benachrichtigungen,
jeweils einmal. Einladungscodes erscheinen nie in Benachrichtigungen.

## Fenster

Links ist die Seitenleiste: die Seiten, neben "Meldungen" eine Zahl, solange du etwas
noch nicht quittiert hast, deine Pools mit ihrem Zustand und ganz unten
"Pausieren". Der Cursor des Logos
blinkt, während etwas übertragen wird und nichts dich braucht.

### Übersicht

![Die Übersicht: eine Sache braucht dich, darunter die Tafel mit Pools und Geräten](screenshots/overview.png)

- **Der Kasten oben** sagt in einem Satz, wie es steht: "Alles in Ordnung",
  "Überträgt", "Pausiert bis …" oder wie viele Dinge dich brauchen.
- **Was dich braucht**, steht darunter, je mit einem Knopf, der dorthin führt, wo es
  gelöst wird: eine Datei mit zwei Versionen, ein Alarm, den niemand quittiert hat (auch
  einer des Hubs), ein Ordner mit einem Fehler, ein Pool, der dieses Gerät nicht
  aufgenommen oder vielleicht entfernt hat, mit dem wahrscheinlichen Grund und was zu tun ist.
- **Die Tafel** hat eine Zeile pro Pool und eine Spalte pro Gerät, dieses zuerst:
  "Aktuell", beim Empfangen den Prozentsatz, "Offline" (mit der Anzahl fehlender
  Dateien, falls es welche gibt), "Pausiert" (dieses Gerät) oder "Unbekannt". Bei einem
  anderen Gerät, das nicht aktuell ist, steht auch, wann es das zuletzt war oder wann es
  zuletzt gesehen wurde, sofern das bekannt ist und dieses Gerät nicht pausiert ist. Ein Strich heisst, dass das Gerät nicht in diesem Pool ist.
- **Die Symbole** der Geräte sind geraten. Mit einem Klick darauf wählst du Laptop,
  Desktop oder Server; das merkt sich dieses Gerät nur für sich.

### Pause

![Die Übersicht während der Pause: dieses Gerät ist pausiert, die anderen sind unbekannt](screenshots/paused.png)

"Pausieren" unten in der Seitenleiste oder im Tray-Menü hält die Synchronisation auf
diesem Gerät an: alle Pools, beide Richtungen, zum Beispiel um unterwegs Akku zu sparen.
Du wählst "Für 1 Stunde", "Bis morgen früh" (6 Uhr) oder "Bis ich fortsetze". Deine
Dateien bleiben benutzbar; was sich inzwischen ändert, wird danach nachgeholt.
"Fortsetzen" steht dann an der Stelle von "Pausieren" und beendet die Pause vorzeitig.

- **Während der Pause** hört dieses Gerät niemanden: Es ist auf der Tafel "Pausiert", die
  anderen sind "Unbekannt". Was dich braucht, bleibt aufgelistet. Gleich nach dem
  Pausieren kann in der Übersicht noch stehen: "Übertragungen werden noch beendet."
- **Was die anderen Geräte braucht, wird abgelehnt**, zum Beispiel einen Pool anlegen oder
  ihm beitreten, einladen oder bei einem Konflikt eine Version wählen. Das Fenster sagt
  "Die Synchronisation ist pausiert" und bietet daneben "Fortsetzen" an. Nachschauen,
  Wiederherstellen und die meisten Einstellungen gehen weiterhin.
- **Backups dieses Geräts warten**, bis du fortsetzt; die auf dem Hub gehen weiter.
- **Nach dem Fortsetzen** steht kurz "Läuft wieder an". Kommt die Synchronisation nicht
  zurück, sagt die Übersicht "Die Synchronisation ist nach der Pause nicht wieder
  angelaufen", mit dem Grund und "Nochmals versuchen". blackup versucht es auch von selbst weiter.
- **Vergessen?** Nach 24 Stunden erinnert dich ein Alarm.

Den Knopf gibt es ab blackup 0.7 auf diesem Gerät. Was genau abgelehnt wird und was weiterläuft,
und die Kommandozeile: [operation.de.md, Abschnitt 6](operation.de.md#6-pausieren).

### Pool hinzufügen

- **Neuen Pool anlegen:** Name und Ordner; danach wird der Einladungscode angezeigt.
- **Mit einem Code beitreten:** den Einladungscode einfügen; Zielordner und lokaler
  Name sind optional.

Ein Name darf nicht wie eine Pool-ID aussehen (genau 16 Zeichen, nur die Buchstaben a bis
z und die Ziffern 2 bis 7); das Fenster sagt es dann, und du wählst einen anderen. Hat der
Pool, dem du beitrittst, einen solchen Namen, gib einen lokalen Namen ein. Ein Pool, der
schon so heisst, behält seinen Namen, siehe [README](../README.de.md#befehle).

### Pool

![Die Seite eines Pools mit ihren Tabs und Geräten](screenshots/pool.png)

Die Seite eines Pools zeigt seinen Ordner und Zustand und hat fünf Tabs. "Geräte" ist
der erste: jedes Gerät mit seinem Stand ("Aktuell" oder wie viel fehlt) und, wenn es offline
ist, wann es zuletzt gesehen wurde. "Nie gesehen" steht nur da, wenn das sicher ist. Die anderen Tabs sind unten beschrieben.

**Gerät einladen** (sobald dieses Gerät im Pool ist) zeigt den Code. "Code kopieren" legt ihn in die Zwischenablage und
leert diese nach 60 Sekunden wieder, wenn sie noch den Code enthält.

### Konflikte

Der Tab "Konflikte" hat einen Eintrag pro Datei, die auf zwei Geräten gleichzeitig
geändert wurde, und zeigt, wie viele es sind. Ein Eintrag hat die Version, die **jetzt
gültig** ist (mit dem Gerät, von dem sie stammt, solange das sicher ist), und die
**andere Version**, je mit Datum und Grösse. Eine Datei kann mehrere andere Versionen
haben, etwa wenn drei Geräte sie geändert haben. Um eine Version zu wählen, braucht es
blackup 0.5 oder neuer auf diesem Gerät.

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
  solange der Pool Versionen behält (Standard 7 Tage). Im Tab "Frühere Versionen"
  steht es bei der Datei; eine dort abgelegte andere Version ist
  mit "andere Version …" markiert und kommt neben der Datei zurück.
- **Nicht aufgelistet:** Versionen von Syncthings eigenen Dateien (etwa
  `.stignore.sync-conflict-…`) und Dateien, die Syncthing noch herunterlädt.

### Aktivität

Der Tab "Aktivität" hat vier Teile.

- **Änderungen:** der Verlauf des Pools, filterbar nach Pfadpräfix und Gerät.
- **Ausstehend:** was ein Gerät noch braucht (Einträge und Bytes), pro
  Gerät.
- **Statistik:** Änderungen pro Tag der letzten 7 Tage, aufgeteilt in lokale
  Änderungen und Änderungen von anderen.
- **Pool-Ereignisse:** das Ereignisprotokoll des Pools, einschliesslich
  Ereignissen, die keine Wirkung hatten, und warum.

### Frühere Versionen

Der Tab "Frühere Versionen" listet die Versionen einer Datei oder eines Ordners
(ein leerer Pfad bedeutet den ganzen Pool), von diesem Gerät und vom Hub. Wenn der Hub gefragt
wird, kann das eine Weile dauern. "Wiederherstellen" schreibt eine Version in einen
neuen Ordner (nichts wird überschrieben) oder, nach einer Bestätigung, an
Ort und Stelle. An Ort und Stelle behält blackup zuerst den aktuellen Stand
als frühere Version "auf diesem Gerät" (eine `local:`-Version im Ordner
`.stversions` des Pools, so lange, wie der Pool lokale Versionen behält), er
lässt sich also wiederherstellen. Das Ergebnis zeigt die wiederhergestellten
Dateien, Ordner und die Grösse sowie das, was übersprungen wurde.

### Pool-Einstellungen

Der Tab "Einstellungen" hat:

- **Ignorierte Dateien:** ein Syncthing-Ignore-Muster pro Zeile
  (zum Beispiel `node_modules` oder `*.tmp`). Ignorierte Dateien werden weder
  gesendet noch empfangen. Wurde die Liste anderswo geändert, während du
  geschrieben hast, zeigt dir das Speichern zuerst die neue Liste und ändert
  nichts: Übernimm sie mit "Diese Liste übernehmen", oder speichere noch einmal,
  dann ersetzt dein Text sie.
- **Frühere Versionen auf diesem Gerät:** wie viele Tage ersetzte und gelöschte
  Dateien von diesem Gerät zurückgeholt werden können.
- **Neue Geräte:** den Pool öffnen oder schliessen. Ein geschlossener
  Pool weist neue Geräte auch mit gültigem Einladungscode ab.
- **Gerät entfernen:** ein anderes Gerät entfernen (seine Dateien bleiben
  dort).
- **Pool verlassen:** dieses Gerät hört auf, den Pool zu synchronisieren; der
  Ordner und seine Dateien bleiben hier, und auf anderen Geräten wird nichts
  gelöscht.

### Hub und Backup

![Hub und Backup: die Backups der Pools und der Zugang zum Hub](screenshots/hub-backup.png)

- **Backups deiner Pools:** die Borg-Backups des Hubs, mit Zustand, letztem Backup, Anzahl
  der Archive und Grösse. "Backup-Einstellungen" ändert sie innerhalb der Grenzen,
  die der Hub erlaubt: Wartezeit nach der letzten Änderung, längstes
  Intervall, wie viele tägliche, wöchentliche und monatliche Backups
  behalten werden, und der Schwund-Schutz. Jedes Feld zeigt das erlaubte
  Minimum oder Maximum, und Werte ausserhalb werden abgewiesen, bevor etwas
  gesendet wird. Die Grenzen selbst lassen sich nur auf dem Hub ändern
  (`blackup backup remote-settings allow`).
- **"Der Hub ist nicht erreichbar"** heisst nicht, dass ein Backup fehlgeschlagen ist: Der
  Hub macht sie von selbst. Die Liste zeigt dann, was der Hub zuletzt gesagt hat.
- **Eigene Backups dieses Geräts:** dasselbe für Backups, die dieses Gerät macht, falls es
  welche gibt. Diese werden auf dem Gerät mit `blackup backup` geändert.
- **Zugang zum Hub:** das SSH-Ziel des Hubs eingeben und "Einrichten" drücken. Das
  Fenster zeigt dann den Wiederherstellungs-Schlüssel und die Zeile für die
  `authorized_keys` des Hubs, jeweils mit einem Kopierknopf. Die Zeile fügst
  du auf dem Hub mit `scripts/hub/allow-restore.sh` hinzu ([hub.de.md](hub.de.md)
  Abschnitt 8.2). Sobald der Hub antwortet, sind beide zugeklappt; "Schlüssel für den Hub
  anzeigen" holt sie zurück. Auch die Version des Hubs steht hier und wie ein
  älterer Hub aktualisiert wird. "Hub-Zugang entfernen" fragt nach einer Bestätigung und
  verhindert nur, dass dieses Gerät den Hub fragt.

### Meldungen

- **Jetzt:** was dich braucht und noch nicht vorbei ist, von diesem Gerät und vom Hub. Ein
  Knopf führt dorthin, wo die Ursache gelöst wird: "Zu Hub und Backup", "Zum Pool" oder
  "Zur Übersicht"; er fehlt, wenn das in diesem Fenster nicht geht, etwa bei einer vollen
  Platte. Du kannst eine Meldung oder alle quittieren: Sie bleibt, bis ihre Ursache weg ist, zählt
  und erinnert aber nicht mehr. Hinweise ("lange nicht gesehen") stehen für sich.
- **Früher:** was gelöst ist.
- **Wohin Meldungen gehen:** E-Mail, Handy (ntfy) und Monitor (Uptime Kuma), je mit einem
  Schalter, der sofort wirkt, "Ändern" für die Einstellungen und einem Knopf
  "Test senden", darunter, wann etwas gemeldet wird (ab wann fehlschlagende Backups ein
  Alarm sind, die Warnschwelle für den Speicherplatz, das Erinnerungsintervall).
  Geheimnisse liegen in Dateien auf der Platte: den Pfad der Datei eingeben. Ein leer
  gelassenes Feld behält seinen Wert.

### Einstellungen

- **Dieses Gerät:** der Gerätename, der dieses Gerät in allen Pools umbenennt (solange der
  Steuerordner eines Pools noch nicht synchronisiert ist, lehnt blackup
  ab, und das Fenster zeigt dessen Text), und feste Adressen, eine pro Zeile, für ein
  Gerät, das andere nicht von selbst finden (zum Beispiel ein Server mit fester IP). Das
  Fenster zeigt pro Pool, ob die Adressen schon bekannt gemacht sind.
- **Darstellung:** Sprache ("Systemsprache" oder eine der mitgelieferten Sprachen) und
  Farbschema (wie das System, hell oder dunkel). Beides wirkt sofort; die Sprache ändert
  auch das Tray-Menü.
- **Start und Benachrichtigungen:** "Beim Anmelden starten, ohne das Fenster zu öffnen" und
  Desktop-Benachrichtigungen für neue Alarme und neue Konflikte. Jeder Schalter wird
  sofort gespeichert.
- **Updates:** siehe unten. Hier stehen auch die Versionen des Fensters und von blackup
  und die API-Stufe (die letzten beiden als Strich, solange blackup nicht läuft).
- **Datenverkehr:** empfangene und gesendete Bytes pro Gerät: heute, die letzten 7 Tage und
  insgesamt.
- **Erweitert:** absoluter Pfad des Programms `blackup`, das die GUI startet und mit dem
  sie spricht.

### Updates

Gibt es ein neueres Release, steht in der Übersicht "Version … ist verfügbar", und es
kommt eine Benachrichtigung pro Version. **Jetzt aktualisieren** lädt es herunter, prüft
es, ersetzt Daemon und GUI und startet den Daemon neu; der Fortschritt wird angezeigt,
und das Schliessen des Fensters hält das Update nicht an. Läuft die neue Version nicht,
kommt die alte zurück, und der Grund steht da. Deine Dateien bleiben unberührt. Danach
startet **Fenster neu starten** die neue GUI; von selbst startet sie nie neu.

Unter "Einstellungen" stehen **Jetzt prüfen** und der Schalter für die tägliche Prüfung.
Sie fragt GitHub nach dem neuesten Release und sendet nichts über das Gerät. Eine
Installation, die anders gepflegt wird (der Hub), zeigt statt des Knopfs, wie. Details und
Kommandozeile: [operation.de.md](operation.de.md) §2.1. Braucht blackup 0.6 auf
diesem Gerät.

### Wenn blackup nicht läuft

Die Übersicht sagt dann "blackup läuft nicht" mit dem Grund und bietet "blackup starten"
an; die anderen Seiten zeigen ein Banner mit demselben Knopf. Die Tafel behält die Pools,
aber ihr Zustand ist "Unbekannt".

Mit einer systemd-User-Unit führt die GUI `systemctl --user start blackup` aus,
andernfalls startet sie `blackup daemon` im Hintergrund (Log in
`~/.local/state/blackup/daemon.log`). Wo ein systemd-User-Manager läuft,
bekommt dieser Daemon einen eigenen Scope (`systemd-run --user --scope`) und
läuft weiter, wenn die GUI beendet wird oder der Desktop den Dienst der GUI
stoppt; ohne systemd (im Container) ist er ein abgelöster Prozess in einer
eigenen Session. Der Programmpfad lässt sich gleich dort ändern.

## Beim Anmelden starten

Beim ersten Start legt die GUI `~/.config/autostart/blackup-gui.desktop` an,
das sie bei der Anmeldung nur mit dem Tray-Symbol startet (`--hidden`).

## Sprache

Die GUI folgt der Systemsprache (Englisch und Deutsch sind enthalten) und
fällt auf Englisch zurück. Meldungen, die vom Daemon kommen, bleiben
englisch, wie in der CLI.

## Dateien

| Datei | Inhalt |
|---|---|
| `~/.config/blackup/gui.json` | GUI-Einstellungen (Programmpfad, Autostart, Benachrichtigungen, Sprache, Darstellung, Gerätesymbole) |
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
- **"blackup ist älter als dieses Fenster":** blackup auf diesem Gerät mit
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
