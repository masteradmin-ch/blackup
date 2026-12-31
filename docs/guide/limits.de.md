# Grenzen

*English: [limits.md](limits.md)*

Das brauchst du, bevor du dich auf blackup verlässt: Hier steht, was es nicht kann.

## Allgemein

- **Nur Linux.** 64 Bit, Intel oder AMD. Für Windows, macOS und Handys gibt es nichts.
- **Synchronisieren ist kein Backup.** Was du auf einem Gerät löschst oder beschädigst, ist bald auf allen gelöscht oder beschädigt. Nur das Backup des Hubs reicht weiter zurück.
- **Kein Teilen mit anderen über einen Link.** Wer in einem Pool ist, hat alle Dateien darin und kann sie ändern und löschen. Auch Geräte aufnehmen und entfernen kann jedes Mitglied.
- **Dateien werden nicht gesperrt.** Ändern zwei Personen dieselbe Datei zur gleichen Zeit, gibt es zwei Versionen, und du wählst. Siehe [Eine Datei, zwei Versionen](conflicts.de.md).
- **Ein entferntes Gerät behält seine Dateien.** Es bekommt nichts Neues mehr, aber blackup kann nichts aus der Ferne löschen.
- **Pools können nicht ineinander liegen.** Auch manche Orte werden abgelehnt, zum Beispiel dein ganzer persönlicher Ordner.
- **Hardlinks** (eine Datei unter mehreren Namen) kommen auf den anderen Geräten als getrennte Dateien an.

## Der Hub

- **Er kann alles lesen,** was in seinen Pools liegt. Die Dateien sind dort unverschlüsselt, und er kennt den Schlüssel zum Backup.
- **Nur er macht Backups,** ausser du richtest noch ein anderes Gerät dafür ein. Ist der Hub aus, gibt es keine Backups. Das meldet dir nur Uptime Kuma.
- **Wer den Hub übernimmt, kann auch die Backups löschen.** Musst du dich davor schützen, halte eine weitere Kopie an einem anderen Ort.
- **Er wird auf der Kommandozeile eingerichtet,** und du kümmerst dich selbst um ihn: Betriebssystem, Speicherplatz, Konto für den Speicher.

## Backups

- **Nur mit einer Hetzner Storage Box getestet.** Ein anderer Speicherort geht vielleicht, aber niemand hat es ausprobiert.
- **Ohne beide Schlüssel kann ein Backup wertlos sein.** Ohne die Passphrase kann es niemand lesen. Den Papierschlüssel brauchst du zusätzlich, wenn der Schlüssel im Backup beschädigt ist. Siehe [Backups einschalten](turn-on-backups.de.md).
- **Nicht jedes Speichern ist in einem Backup.** Was zwischen zwei Backups entsteht und wieder gelöscht wird, ist in keinem.
- **Dateien, die gerade geschrieben werden,** können halb fertig im Backup landen. Im nächsten sind sie ganz. Wichtig ist das vor allem bei Datenbanken.
- **Eine volle Storage Box wird nicht im Voraus gemeldet.** Das Backup schlägt fehl, und nach 6 Stunden erfährst du es.

## Frühere Versionen

- **Ohne Verbindung zum Hub** lässt sich nur zurückholen, was dieses Gerät selbst aufbewahrt hat.
- **Zurücksetzen löscht nichts.** Dateien, die es damals noch nicht gab, bleiben. Ein Ordner ist danach also kein genaues Abbild von jenem Tag.
- **Was du selbst änderst oder löschst, bewahrt dein eigenes Gerät nicht auf,** nur die anderen, der Hub und das Backup.
- **Ignorierte Dateien haben keine Versionen.** Wird ein Ordner gelöscht, umbenannt oder verschoben, [legen die anderen Geräte die ignorierten Dateien darin beiseite](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst), normalerweise 7 Tage lang, und löschen sie dann. Was in `node_modules` und ähnlichen Ordnern liegt, wird sofort gelöscht. Geräte mit Version 0.8.0 oder älter löschen alle sofort.
- **Was ein Zurücksetzen ersetzt,** bleibt nur auf dem Gerät, auf dem du es gemacht hast, normalerweise 7 Tage.
- **Eine Änderung, bei der Grösse und Zeit der Datei gleich bleiben,** wird nicht als neue Version erkannt.
- **Sehr lange Pfade** (über 4096 Zeichen) sind im Backup, aber nicht in der Liste.
- **Sehr grosse Pools brauchen Arbeitsspeicher.** Bei 500 000 Dateien kann es etwa 1 GB sein, während du frühere Versionen durchsiehst.

Die vollständige Liste mit allen Einzelheiten: [Backup, vollständig](../backup.de.md#8-grenzen) und [Der Hub, vollständig](../hub.de.md#9-grenzen).
