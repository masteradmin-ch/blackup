# Wann Backups laufen und wie lange sie bleiben

*English: [backup-schedule.md](backup-schedule.md)*

Das brauchst du, wenn du öfter sichern oder Backups länger behalten willst, oder wenn der Speicherplatz knapp wird.

Du musst nichts ändern. Ohne Änderung sichert der Hub einen Pool eine Minute nach der letzten Änderung, bei laufenden Änderungen spätestens alle 6 Stunden, und gar nicht, wenn sich nichts geändert hat.

## Die Einstellungen

| Im Fenster | Auf der Kommandozeile | Ohne Änderung | Bedeutung |
|---|---|---|---|
| "Warten nach der letzten Änderung" | `--quiet` | 1 Minute | wie lange Ruhe sein muss, bevor ein Backup beginnt |
| "Spätestens sichern alle" | `--max-interval` | 6 Stunden | nach dieser Zeit läuft ein Backup, auch wenn sich ständig etwas ändert |
| "Alle Backups behalten der letzten" | `--keep-within` | 2 Tage | aus dieser Zeit wird kein Backup gelöscht |
| "Tägliche Backups behalten" | `--keep-daily` | 7 | eines pro Tag, so viele Tage lang |
| "Wöchentliche Backups behalten" | `--keep-weekly` | 4 | eines pro Woche |
| "Monatliche Backups behalten" | `--keep-monthly` | 12 | eines pro Monat |
| "Schwund-Schutz (%)" | `--shrink-guard` | 50 | siehe unten |

**Schwund-Schutz:** Hat ein Pool plötzlich weniger als die Hälfte seiner Dateien, stimmt vielleicht etwas nicht. Der Hub macht dann zwar das Backup, löscht aber keine alten und schlägt Alarm, bis du bestätigst, dass es so gewollt war. Ist der Pool ganz leer, macht er gar kein Backup.

Backups brauchen weniger Platz, als man denkt. Was in mehreren gleich ist, wird nur einmal gespeichert.

## Im Fenster

[Film: Die Backup-Einstellungen eines Pools ändern](https://blackup.app/films/de/hub-settings.mp4)

Der Film öffnet "Hub und Backup" und klickt bei einem Pool auf "Backup-Einstellungen". "Tägliche Backups behalten" wird auf 14 gesetzt und gespeichert. Die Meldung "Auf dem Hub gespeichert." bestätigt es.

Der Hub muss das zuerst erlauben. Mach das einmal, auf dem Hub:

```bash
ssh blackup@hub.example.org
blackup backup remote-settings allow
```

Danach auf einem Gerät, das [mit dem Hub verbunden](connect-to-hub.de.md) ist:

1. Öffne "Hub und Backup".
2. Klicke beim Pool auf "Backup-Einstellungen".
3. Ändere die Werte. Neben jedem Feld steht, was erlaubt ist, zum Beispiel "mindestens" 7 tägliche Backups.
4. Klicke auf "Backup-Einstellungen speichern".

Die Grenzen schützen dich: Ein gestohlenes oder kaputtes Gerät kann die Backups nicht auf fast nichts kürzen. Jede Änderung meldet der Hub. Eigene Grenzen gibst du bei `allow` mit, zum Beispiel `--min-keep-daily 14`. `blackup backup remote-settings deny` nimmt die Erlaubnis wieder zurück.

## Auf der Kommandozeile

Auf dem Hub, ohne Grenzen:

```bash
blackup backup set --keep-daily 14                # für alle Pools
blackup backup set Documents --max-interval 2h    # nur für diesen Pool
blackup backup set Documents --reset              # dieser Pool folgt wieder den allgemeinen Werten
```

Von einem anderen Gerät, wenn der Hub es erlaubt:

```bash
blackup backup set Documents --via-hub --keep-daily 14
```

Ein Backup jetzt gleich, auf dem Hub: `blackup backup run Documents`

## Was schiefgehen kann

- **"Diese Einstellungen lassen sich nur auf dem Hub ändern (blackup backup remote-settings allow)."** Der Hub erlaubt keine Änderungen von anderen Geräten. Erlaube sie wie oben gezeigt.
- **Ein Wert wird abgewiesen.** Er liegt ausserhalb der Grenzen. Ändere ihn auf dem Hub, oder ändere dort die Grenzen.
- **"Bitte nachsehen"** Der Schwund-Schutz hat etwas angehalten. Fehlen die Dateien aus Versehen, [hol sie zuerst zurück](earlier-day.de.md). War es gewollt, führe auf dem Hub aus: `blackup backup run Documents --accept-shrink`
- **Es gibt weniger Backups als erwartet.** Senkst du eine Zahl, werden die überzähligen beim nächsten Backup gelöscht. Sie lassen sich nicht zurückholen.
- **Keine Backups, solange der Hub pausiert ist.** Sie folgen, sobald er fortsetzt.
