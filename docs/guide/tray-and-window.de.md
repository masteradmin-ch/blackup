# Symbol neben der Uhr und Fenster

*English: [tray-and-window.md](tray-and-window.md)*

Das brauchst du, wenn das Symbol neben der Uhr (Tray) fehlt oder grau ist oder das Fenster nicht aufgeht.

Fenster und Tray-Symbol zeigen nur, was blackup macht. Gehen sie nicht, läuft das Synchronisieren trotzdem weiter. `blackup status` im Terminal sagt dir, wie es steht.

## Das Tray-Symbol fehlt

- **Unter GNOME** (dem üblichen Desktop von Ubuntu, Fedora und Debian): GNOME zeigt solche Symbole nur mit einer Erweiterung. Installiere "AppIndicator and KStatusNotifierItem Support", melde dich dann ab und wieder an. Bei Ubuntu ist sie meist schon da.
- **Unter KDE Plasma und XFCE** erscheint das Tray-Symbol von selbst. Schau bei den ausgeblendeten Symbolen nach, hinter dem kleinen Pfeil neben der Uhr.
- **Das Fenster wurde beendet.** "Beenden" im Menü des Tray-Symbols beendet beide. Öffne "blackup" im Menü deines Desktops.
- **Es ist nach jeder Anmeldung weg.** Im Fenster: "Einstellungen", dort "Beim Anmelden starten, ohne das Fenster zu öffnen" einschalten.

Das Fenster zu schliessen beendet es nicht. Es läuft als Tray-Symbol weiter.

## Das Tray-Symbol ist grau

Grau heisst: pausiert, läuft nicht, oder noch nicht bekannt.

1. Klicke auf das Tray-Symbol. Die erste Zeile im Menü sagt, was davon zutrifft.
2. Ist es pausiert, setze fort. Siehe [Pause](pause.de.md).
3. Läuft blackup nicht, starte es. Siehe [blackup startet nicht](does-not-start.de.md).
4. Geht `blackup status` im Terminal und das Tray-Symbol bleibt grau, sucht das Fenster am falschen Ort. Fenster und blackup müssen als derselbe Benutzer laufen, und mit demselben `BLACKUP_HOME`, falls du es gesetzt hast.

Was die anderen Farben heissen: [Das Tray-Symbol](tray-icon.de.md).

## Das Fenster geht nicht auf

Starte es im Terminal und lies, was es sagt:

```bash
~/.local/bin/blackup-gui
```

| Du siehst | Was tun |
|---|---|
| Etwas mit `fuse` oder "mount" | Das Fenster ist ein AppImage, ein Programm in einer einzigen Datei, und braucht Hilfe beim Entpacken: `APPIMAGE_EXTRACT_AND_RUN=1 ~/.local/bin/blackup-gui` |
| `No such file or directory` | Das Fenster ist nicht installiert. Installiere noch einmal ohne `--no-gui`, siehe [Installieren](install.de.md). |
| `Permission denied` | `chmod +x ~/.local/bin/blackup-gui` |
| Zeilen mit `Gtk-Message` | Sie sind harmlos. |

## "blackup ist älter als dieses Fenster"

Das Fenster wurde aktualisiert, blackup selbst aber nicht. Öffne "Einstellungen", "Updates" und klicke auf "Jetzt aktualisieren", oder führe `blackup update` aus. Siehe [Updates](updates.de.md).

Nach einem Update kann das Fenster selbst noch das alte sein. "Fenster neu starten" ändert das.
