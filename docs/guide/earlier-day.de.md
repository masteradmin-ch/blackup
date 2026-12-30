# Einen früheren Tag ansehen

*English: [earlier-day.md](earlier-day.md)*

Das brauchst du, wenn du weisst, wann noch alles stimmte, aber nicht, welche Dateien sich seither geändert haben: Du siehst den ganzen Pool, wie er damals war.

Diese Stände stammen aus den Backups des Hubs. Ohne Hub, der Backups macht, gibt es keine; siehe [Ohne den Hub](without-the-hub.de.md).

[Film: Den Pool ansehen, wie er an einem früheren Tag war](https://blackup.app/films/de/explorer-day.mp4)

Der Film klickt auf "Stand: Jetzt", und ein Kalender geht auf. Tage mit einem Stand sind fett. Nach einem Klick auf einen solchen Tag und auf eine Uhrzeit zeigt die Liste den Pool, wie er damals war. Ein Ordner wird geöffnet, und "Zurück zu jetzt" führt zu heute zurück.

## Im Fenster

1. Öffne den Pool und wähle den Reiter "Frühere Versionen".
2. Klicke auf "Stand: Jetzt". Ein Kalender geht auf. "Fett: Von diesem Tag gibt es einen Stand."
3. Klicke auf einen fetten Tag. Der neueste Stand dieses Tages öffnet sich sofort, und unter dem Kalender stehen seine Uhrzeiten.
4. Klicke auf eine Uhrzeit, wenn du einen früheren willst.
5. Über der Liste steht "So sah der Pool am … aus". Öffne Ordner und Dateien wie gewohnt. Schauen verändert nichts auf deinen Geräten.
6. Klicke auf "Zurück zu jetzt", wenn du fertig bist. Mit den Pfeilen neben dem Datum gehst du einen Stand zurück oder vor.

Von hier aus holst du eine einzelne Datei zurück, wie unter [Eine ältere Version einer Datei holen](older-version.de.md), oder alles auf einmal.

## Einen Ordner oder den ganzen Pool zurücksetzen

[Film: Einen Ordner auf einen früheren Stand zurücksetzen](https://blackup.app/films/de/explorer-reset-folder.mp4)

Im Film ist ein Ordner in einem früheren Stand geöffnet. "Ordner zurücksetzen" zählt zuerst, was sich ändern würde: wie viele Dateien zurückkommen, wie viele ihren alten Inhalt bekommen und wie viele bleiben, weil es sie damals noch nicht gab. Der Film hält bei diesen Zahlen an und bestätigt dann.

1. Wähle den Stand und öffne den Ordner. Für den ganzen Pool bleibst du ganz oben.
2. Klicke auf "Ordner zurücksetzen", oder zuoberst auf "Ganzen Pool zurücksetzen".
3. Lies die Zahlen. Lässt sich etwas nicht wiederherstellen, steht es unter "Welche und warum".
4. Klicke auf "Zurücksetzen".

Das macht das Zurücksetzen:

- Dateien, die sich seither geändert haben, bekommen ihren alten Inhalt.
- Dateien, die seither gelöscht wurden, kommen zurück.
- **Dateien, die seither dazugekommen sind, bleiben.** Zurücksetzen löscht nichts. Der Ordner kann danach also mehr enthalten als damals.
- Das gilt danach auf allen Geräten im Pool.

Was ersetzt wurde, bleibt auf diesem Gerät, und nur auf diesem, als frühere Version: normalerweise bis zu 7 Tage, kürzer, wenn sich eine Datei oft ändert. Du findest es im "Verlauf" jeder Datei mit dem Vermerk "auf diesem Gerät". Auf der Platte liegt es im Ordner `.stversions` im Pool-Ordner.

## Eine Kopie des ganzen Pools

[Film: Einen früheren Stand als Kopie auf diesem Gerät speichern](https://blackup.app/films/de/explorer-copy-pool.mp4)

Der Film wählt einen früheren Stand und klickt auf "Kopie auf diesem Gerät speichern". Alle Dateien dieses Stands kommen in einen neuen Ordner in deinem Download-Ordner, oder in `~/blackup-restore`, wenn es keinen brauchbaren Download-Ordner gibt. Die Rückfrage davor nennt den Ort. Der Pool und deine anderen Geräte ändern sich nicht.

Das ist der vorsichtige Weg: zuerst kopieren, in Ruhe vergleichen und nehmen, was du brauchst.

## Auf der Kommandozeile

```bash
blackup pool browse Documents --at "2026-12-20 18:00"
blackup pool restore Documents "Garden house" --at "2026-12-20 18:00" --in-place --dry-run
blackup pool restore Documents "Garden house" --at "2026-12-20 18:00" --in-place
blackup pool restore Documents . --at "2026-12-20 18:00" --to ~/documents-dezember
```

`--dry-run` zeigt die Zahlen und ändert nichts. Der Punkt in der letzten Zeile steht für den ganzen Pool.

## Was schiefgehen kann

- **Kein Tag ist fett.** Von diesem Pool gibt es noch kein Backup, oder dieses Gerät hat keinen Zugang zum Hub. Siehe [Frühere Versionen fehlen](versions-missing.de.md).
- **"Diesen Stand gibt es nicht mehr."** Alte Backups werden mit der Zeit ausgedünnt. Nimm einen Stand daneben. Siehe [Wann Backups laufen und wie lange sie bleiben](backup-schedule.de.md).
- **"Es ist nicht genug Platz frei."** Die Kopie eines ganzen Pools braucht so viel Platz, wie der Pool damals hatte. Schaff Platz, kopiere nur einen einzelnen Ordner, oder nimm auf der Kommandozeile `--to` mit einem Ordner auf einer anderen Platte.
- **Du hast den falschen Ordner zurückgesetzt.** Setze ihn noch einmal zurück, auf den neuesten Stand vor deinem Fehler. Für Änderungen, die nach diesem Backup kamen, öffne den "Verlauf" der Datei und setze sie auf die Version "auf diesem Gerät" zurück.
