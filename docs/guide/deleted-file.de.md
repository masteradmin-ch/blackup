# Eine gelöschte Datei finden

*English: [deleted-file.md](deleted-file.md)*

Das brauchst du, wenn eine Datei oder ein Ordner weg ist und du sie zurückhaben willst, auch wenn du nicht mehr weisst, wo sie lag.

[Film: Einen gelöschten Ordner finden und zurückholen](https://blackup.app/films/de/explorer-bring-back.mp4)

Im Film fehlt ein Ordner im Pool. Ein Teil des Namens im Suchfeld genügt, und er erscheint, als gelöscht markiert. "Verlauf" zeigt seinen letzten Stand, und "Zurückholen" legt ihn wieder dorthin, wo er war.

## Im Fenster

1. Öffne den Pool und wähle den Reiter "Frühere Versionen".
2. Tippe einen Teil des Namens in "Im ganzen Pool suchen". Gross- und Kleinschreibung spielt keine Rolle.
3. Gelöschte Dateien und Ordner sind grau, und es steht "Gelöscht" dabei und, soweit bekannt, wann das war. Das Häkchen bei "Gelöschte zeigen" muss gesetzt sein; das ist es, wenn du es nicht geändert hast.
4. Klicke in der Zeile auf "Verlauf". Du siehst alle Stände, die es noch gibt, und wo sie liegen.
5. Klicke beim gewünschten Stand auf "Zurückholen", meist beim neuesten. Das Fenster sagt, was zurückkommt.
6. Bestätige noch einmal mit "Zurückholen".

Die Datei liegt wieder am alten Ort, und bald auch auf allen anderen Geräten im Pool.

Ist es ein Ordner, und du willst zuerst sehen, was darin ist? Klicke in seinem Verlauf auf "Ansehen". Das verändert nichts.

Willst du den Inhalt, ohne ihn in den Pool zurückzulegen? Dann wähle "Woanders speichern…" und einen Ordner ausserhalb aller Pools.

## Auf der Kommandozeile

Suchen, die Stände ansehen, einen davon zurückholen:

```bash
blackup pool browse Documents --search norway
blackup pool versions Documents "Trip to Norway"
blackup pool restore Documents "Trip to Norway" --version backup:Documents-2026-12-20T09:41:00Z --in-place
```

Der zweite Befehl listet die Stände auf. Kopiere den Text aus der Spalte `ID` in den dritten. Ohne `--in-place` landen die Dateien in einem neuen Ordner unter `~/blackup-restore/`, und der Pool bleibt, wie er ist.

## Was schiefgehen kann

- **"Nichts gefunden."** Versuch es mit einem kürzeren Teil des Namens. Kommt immer noch nichts, wurde die Datei vielleicht vor dem ersten Backup gelöscht, oder ihre Versionen sind abgelaufen. Siehe [Woher die Versionen kommen](where-versions-come-from.de.md).
- **Die Suche findet nur wenig.** Ohne Hub kennt blackup nur, was dieses Gerät aufbewahrt hat, und was du auf ihm selbst gelöscht hast, bewahrt es nicht auf. Schau auf einem anderen Gerät im Pool nach: Dort ist die Datei aufbewahrt. Siehe [Ohne den Hub](without-the-hub.de.md).
- **"Gerade nicht möglich: Der Hub ist nicht erreichbar."** Der Stand liegt auf dem Hub oder im Backup. Versuch es wieder, wenn der Hub erreichbar ist. Siehe [Frühere Versionen fehlen](versions-missing.de.md).
- **Die Datei war nie im Pool.** Dateien, auf die die Ignorierliste passt, werden nicht synchronisiert und haben keine Versionen. Wurde ihr Ordner auf einem anderen Gerät gelöscht, kannst du sie vielleicht noch einige Tage lang [zurückholen](ignored-files.de.md#die-dateien-zurückholen).
