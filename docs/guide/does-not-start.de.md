# blackup startet nicht

*English: [does-not-start.md](does-not-start.md)*

Das brauchst du, wenn das Fenster "blackup läuft nicht" sagt, das Terminal `blackup daemon is not running`, oder wenn die Synchronisation nach einer Pause nicht zurückkommt.

blackup hat zwei Teile: ein Programm im Hintergrund, das synchronisiert (der Daemon), und das Fenster, das es zeigt. Hier geht es um das erste.

[Film: blackup im Fenster starten](https://blackup.app/films/de/start-blackup.mp4)

Im Film zeigt das Fenster "blackup läuft nicht". Ein Klick auf "blackup starten", kurz warten, und die Übersicht sagt "Alles in Ordnung".

## Im Fenster

1. Klicke auf "blackup starten". Das kann einen Moment dauern.
2. Klappt es nicht, lies die Zeile "Grund".
3. Findet das Fenster das Programm nicht, trag unter "Programm" ein, wo es liegt, und klicke auf "Pfad speichern". Meist ist es `/home/you/.local/bin/blackup`.

## Auf der Kommandozeile

1. Versuch, es zu starten, und schau nach:

   ```bash
   systemctl --user start blackup
   blackup status
   ```

2. Immer noch nichts? Das Ende des Logs nennt den Grund:

   ```bash
   systemctl --user status blackup
   journalctl --user -u blackup -n 50
   ```

   Ohne systemd: Starte es von Hand mit `blackup daemon` und lies, was es schreibt.

## Was steht da?

| Meldung | Was tun |
|---|---|
| `blackup daemon is still starting, try again in a moment` | Warte. Es kann bis zu 90 Sekunden dauern. |
| `cannot run syncthing: …` | Syncthing fehlt. Mit diesem Programm überträgt blackup die Dateien. Installiere Version 2 oder neuer, siehe [Installieren](install.de.md). |
| `syncthing … is too old, need v2.x or newer` | Die Pakete von Debian und Ubuntu sind zu alt. Nimm Syncthing von dessen eigener Seite, siehe [Installieren](install.de.md). |
| `another blackup daemon is already running for this BLACKUP_HOME` | Es läuft schon. Läuft es doppelt, beende das, das du von Hand gestartet hast. |
| `config.json: json: unknown field "…"` | In der Datei mit den Einstellungen ist ein Tippfehler, oder sie stammt von einem neueren blackup. Korrigiere die Zeile, siehe [config.json und Umgebung](configuration.de.md). |
| `default_pool_dir must be an absolute path` | Schreib in `config.json` den ganzen Pfad, mit `/` am Anfang und ohne `~`. |
| `the running daemon is older; restart it` | `systemctl --user restart blackup` |

## Nach einer Pause

"Die Synchronisation ist nach der Pause nicht wieder angelaufen" heisst: blackup läuft, Syncthing aber nicht. blackup versucht es alle 30 Sekunden von selbst. "Nochmals versuchen" tut es sofort. Bleibt es so, steht der Grund im Log; meist ist es einer aus den ersten drei Zeilen der Tabelle. Das Gerät neu zu starten ist einen Versuch wert.

## Was schiefgehen kann

- **Es läuft, aber nach der nächsten Anmeldung nicht mehr.** Mit `systemctl --user enable blackup` startet es, wenn du dich anmeldest.
- **Es hört auf, wenn du dich abmeldest.** Das ist normal. Für ein Gerät, das ohne dich weiterlaufen soll, etwa einen Server: `loginctl enable-linger`
- **Das Terminal sagt, es laufe nicht, das Fenster geht aber.** Beide müssen als derselbe Benutzer laufen. Hast du `BLACKUP_HOME` gesetzt, setz es für beide.
