# Hier anfangen, wenn etwas nicht stimmt

*English: [something-is-wrong.md](something-is-wrong.md)*

Das brauchst du, wenn blackup eine Meldung, eine Farbe oder ein Wort zeigt, das du nicht verstehst, oder wenn Dateien nicht ankommen. Such, was du siehst, und folge dem Link.

Deine Dateien bleiben, wo sie sind. Ist blackup nicht sicher, hört es eher auf zu synchronisieren, als etwas zu verändern. Meistens eilt es also nicht. Die Ausnahme: Wurde eine Datei aus Versehen gelöscht oder überschrieben, [hol sie bald zurück](deleted-file.de.md). Ohne einen Hub, der Backups macht, bleibt der alte Inhalt nur 7 Tage.

## Zuerst schauen

1. Öffne das Fenster. Die erste Zeile der Übersicht sagt, wie es steht, und die Liste darunter, was dich braucht. "Ansehen" oder "Wählen" führt an die richtige Stelle.
2. Oder im Terminal: `blackup status`. Probleme stehen unter der Tabelle.

## Was sagt das Fenster?

| Du siehst | Geh zu |
|---|---|
| "blackup läuft nicht" | [blackup startet nicht](does-not-start.de.md) |
| "blackup startet noch" | Warte eine Minute. Bleibt es so: [blackup startet nicht](does-not-start.de.md) |
| "blackup ist älter als dieses Fenster" | "Jetzt aktualisieren" unter "Einstellungen", "Updates". Siehe [Updates](updates.de.md) |
| "Die Synchronisation ist pausiert" | Klicke auf "Fortsetzen". Siehe [Pause](pause.de.md) |
| "Die Synchronisation ist nach der Pause nicht wieder angelaufen" | [blackup startet nicht](does-not-start.de.md) |
| "Offline" bei einem anderen Gerät | Es ist aus, oder [die Geräte finden sich nicht](devices-do-not-connect.de.md) |
| Lange "Tritt bei", oder "Dieses Gerät wurde in … nicht aufgenommen" | [Der Beitritt wird nicht fertig](joining-does-not-finish.de.md) |
| "Der Ordner von … hat einen Fehler", "Mit … stimmt etwas nicht" | [Ein Pool zeigt einen Fehler](pool-error.de.md) |
| "Dieses Gerät wurde vielleicht aus … entfernt" | [Ein Pool zeigt einen Fehler](pool-error.de.md) |
| "… hat zwei Versionen", "… haben mehrere Versionen" | Es ist nichts kaputt, du musst nur wählen. Siehe [Eine Datei, zwei Versionen](conflicts.de.md) |
| "Der Hub ist nicht erreichbar", "Es ist kein Hub eingerichtet" | [Frühere Versionen fehlen](versions-missing.de.md) |
| "Diese Liste ist nicht vollständig" | [Frühere Versionen fehlen](versions-missing.de.md) |
| "Schlägt fehl", "Fehler in der Konfiguration", "Bitte nachsehen" bei einem Backup | [Zustände und Meldungen](states-and-messages.de.md#zustände-eines-backups) |
| Etwas unter "Meldungen" | [Zustände und Meldungen](states-and-messages.de.md#meldungen) |

## Was sagt das Terminal?

| Du siehst | Geh zu |
|---|---|
| `blackup daemon is not running` | [blackup startet nicht](does-not-start.de.md) |
| `the running daemon is older; restart it` | `systemctl --user restart blackup` |
| `syncing is paused on this device; resume it first` | `blackup resume` |
| `hub not reachable: …` | [Frühere Versionen fehlen](versions-missing.de.md) |
| `invalid invite code: …`, `this device is already in pool …` | [Der Beitritt wird nicht fertig](joining-does-not-finish.de.md) |
| ein Pool im Zustand `error` | [Ein Pool zeigt einen Fehler](pool-error.de.md) |

## Es gibt keine Meldung, aber …

- **Eine Datei kommt auf dem anderen Gerät nicht an.** Prüfe der Reihe nach: Ist eines der Geräte pausiert oder offline? Steht die Datei auf der Liste der [Dateien, die nicht synchronisiert werden](ignored-files.de.md)? Unter "Aktivität", "Ausstehend", siehst du, was einem Gerät noch fehlt.
- **Eine Datei ist weg.** [Eine gelöschte Datei finden](deleted-file.de.md)
- **Eine Datei hat den falschen Inhalt.** [Eine ältere Version einer Datei holen](older-version.de.md)
- **Das Symbol neben der Uhr (Tray) fehlt.** [Symbol neben der Uhr und Fenster](tray-and-window.de.md)
- **Es geht langsam.** Vielleicht reden die Geräte über einen Vermittlungsserver miteinander. Siehe [Geräte finden sich nicht](devices-do-not-connect.de.md)

## Das Log

Das Log ist das Tagebuch von blackup. Es hilft, wenn eine Meldung zu wenig sagt.

```bash
journalctl --user -u blackup            # der übliche Fall
less ~/.local/state/blackup/daemon.log  # wenn blackup ohne systemd läuft
```

Du hast hier nichts gefunden? [Melde das Problem](https://github.com/masteradmin-ch/blackup/issues). Schreib, was du gemacht hast, was du gesehen hast und welche Version `blackup version` zeigt. Die Seite ist öffentlich: Nimm Dateinamen, Adressen und alles andere Private heraus, und veröffentliche nie einen Einladungscode.
