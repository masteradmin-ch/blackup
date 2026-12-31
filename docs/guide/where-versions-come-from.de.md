# Woher die Versionen kommen

*English: [where-versions-come-from.md](where-versions-come-from.md)*

Das brauchst du, wenn du dich fragst, warum die eine alte Version da ist und die andere nicht, oder wie weit du zurückgehen kannst.

blackup findet frühere Versionen an drei Orten. Im Verlauf einer Datei steht der Ort in jeder Zeile.

| Ort | Was dort liegt | Wie lange es bleibt |
|---|---|---|
| "auf diesem Gerät" | Was eine Änderung von einem anderen Gerät oder ein Zurücksetzen hier ersetzt oder gelöscht hat | 7 Tage, wenn du nichts änderst, kürzer, wenn sich die Datei oft ändert |
| "auf dem Hub" | Dasselbe, vom Hub aufbewahrt | wie auf dem Hub eingestellt, ohne Änderung auch 7 Tage |
| "im Backup" | Der ganze Pool zum Zeitpunkt jedes Backups | ohne Änderung bis zu 12 Monate, je weiter zurück, desto weniger Stände |

Die ersten beiden brauchen kein Backup. Der dritte braucht einen Hub mit [eingeschalteten Backups](turn-on-backups.de.md), und dieses Gerät muss [mit dem Hub verbunden](connect-to-hub.de.md) sein.

## Was das für dich heisst

- **Was du selbst änderst oder löschst, bewahrt dein eigenes Gerät nicht auf.** Überschreibst oder löschst du auf dem Laptop eine Datei, behält der Laptop keine Kopie davon. Die anderen Geräte schon, denn dort kommt die Änderung von aussen. Such sie also auf dem anderen Gerät, auf dem Hub oder im Backup.
- **Ignorierte Dateien haben keine Versionen.** Löschst, verschiebst oder benennst du einen Ordner um, legen die anderen Geräte die ignorierten Dateien darin beiseite, so viele Tage, wie dort Versionen bleiben. In der Liste der früheren Versionen stehen sie nicht: Ein Hinweis unter "Meldungen" sagt, wo sie sind. Siehe [Dateien, die nicht synchronisiert werden](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst).
- **Ein Backup ist ein Foto, kein Film.** Es läuft kurz nachdem sich nichts mehr ändert, und bei laufenden Änderungen spätestens alle 6 Stunden. Was zwischen zwei Backups gespeichert und wieder überschrieben wurde, ist in keinem davon.
- **Alte Backups werden weniger.** Ohne Änderung bleiben alle Backups der letzten 2 Tage, dann eines pro Tag für 7 Tage, eines pro Woche für 4 Wochen und eines pro Monat für 12 Monate.
- **Versionen auf diesem Gerät brauchen hier Platz.** Sie liegen im Ordner `.stversions` im Pool-Ordner. Dieser Ordner wird nicht synchronisiert.

## Ändern, wie lange dieses Gerät Versionen behält

1. Öffne den Pool und wähle den Reiter "Einstellungen".
2. Ändere unter "Frühere Versionen auf diesem Gerät" das Feld "Lokale Versionen behalten (Tage)".
3. Klicke auf "Speichern".

Die Zahl gilt nur für dieses Gerät. Bei 0 wird nichts aufbewahrt, ausser dem, was ein Zurücksetzen ersetzt, und beiseitegelegten ignorierten Dateien: Sie bleiben 7 Tage. Eine kleinere Zahl löscht ältere Versionen innerhalb einer Stunde, auch beiseitegelegte ignorierte Dateien.

Auf der Kommandozeile:

```bash
blackup pool set Documents --keep-versions 30d     # oder: 36h, off
```

Wie lange Backups bleiben, wird auf dem Hub eingestellt: [Wann Backups laufen und wie lange sie bleiben](backup-schedule.de.md).

## Was schiefgehen kann

- **Du hast dich auf die Versionen als Backup verlassen.** Geht dieses Gerät verloren, sind auch seine Versionen weg. Nur der Hub und sein Backup sind ein zweiter Ort.
- **Die Platte wird voll.** Grosse Dateien, die sich oft ändern, brauchen Platz in `.stversions`. Behalte die Versionen weniger Tage.
- **Eine Version steht in der Liste, lässt sich aber nicht holen.** Sie liegt auf dem Hub oder im Backup, und der Hub ist nicht erreichbar. Siehe [Ohne den Hub](without-the-hub.de.md).
