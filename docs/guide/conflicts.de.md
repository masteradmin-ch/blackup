# Eine Datei, zwei Versionen

*English: [conflicts.md](conflicts.md)*

Das brauchst du, wenn blackup sagt "offer.md hat zwei Versionen". Man nennt das einen Konflikt: Zwei Geräte haben dieselbe Datei geändert, bevor sie sich austauschen konnten, zum Beispiel weil eines offline war.

Verloren ist nichts. Beide Versionen sind da, und du wählst, welche gelten soll.

[Film: Einen Konflikt lösen](https://blackup.app/films/de/conflict-solve.mp4)

Im Film hat die Datei `offer.md` zwei Versionen. "Unterschiede anzeigen" zeigt die Zeilen, die nicht gleich sind. Dann wird die andere Version gewählt und mit "Ja, so machen" bestätigt. Am Schluss sagt das Fenster "Bei 1 Datei erledigt." und verlinkt die weggelegte Version.

## Im Fenster

1. Klicke in der Übersicht neben der Datei auf "Wählen". Oder öffne den Pool und wähle den Reiter "Konflikte".
2. Du siehst beide Versionen mit Datum und Grösse: "Jetzt gültig" ist die, die den Namen der Datei trägt. "Andere Version" ist die, die daneben liegt.
3. Klicke auf "Unterschiede anzeigen". Zeilen mit - stehen nur in der gültigen Version, Zeilen mit + nur in der anderen. Das geht bei Textdateien, nicht bei Bildern oder Office-Dokumenten. Öffne bei diesen beide Dateien im Pool-Ordner und vergleiche sie.
4. Wähle:
   - "Die gültige behalten": Die Datei bleibt, wie sie ist.
   - "Version vom … verwenden": Die andere Version tritt an ihre Stelle.
5. Das Fenster sagt, was passieren wird. Klicke auf "Ja, so machen".

Die Wahl gilt für alle Geräte. Die nicht gewählte Version wird weggelegt und lässt sich noch 7 Tage zurückholen, falls du diese Zahl nicht geändert hast. Du findest sie auf diesem Gerät unter "Frühere Versionen".

Brauchst du etwas aus beiden Versionen? Öffne beide Dateien, kopiere den fehlenden Teil in die gültige, speichere sie und wähle dann "Die gültige behalten".

## Viele Dateien auf einmal

[Film: Viele Konflikte auf einmal lösen](https://blackup.app/films/de/conflict-many.mp4)

Im Film haben sechs Dateien zwei Versionen, vier davon im Ordner `Invoices`. Der Ordnerfilter zeigt nur diese vier. "Bei allen die gültige behalten" erledigt sie zusammen, und zwei Dateien bleiben übrig.

1. Tippe den Anfang des Pfads in "Ordnerfilter", zum Beispiel `Invoices/`.
2. Klicke auf "Bei allen die gültige behalten". Betroffen sind nur die Dateien, die du siehst.
3. Klicke auf "Ja, so machen".

Oder setze bei einzelnen Dateien ein Häkchen, oder bei "Alle angezeigten auswählen". Dann kannst du auch auf "Bei den ausgewählten die andere verwenden" klicken.

## Hier geändert, dort gelöscht

[Film: Hier geändert, dort gelöscht](https://blackup.app/films/de/conflict-deleted.mp4)

Im Film wurde die Datei auf einem Gerät gelöscht und auf einem anderen geändert. Beim Eintrag steht "Hier gelöscht". Nach "Version vom … zurückholen" und der Bestätigung ist die Datei wieder da.

Brauchst du die Datei nicht mehr, wähle "Gelöscht lassen".

## Auf der Kommandozeile

```bash
blackup pool conflicts Documents                              # auflisten
blackup pool conflicts Documents resolve                      # eine nach der anderen entscheiden
blackup pool conflicts Documents resolve --all --keep current # überall die gültige behalten
```

Der zweite Befehl fragt bei jeder Datei. Tippe einen Buchstaben und drücke die Eingabetaste: `k` behält die gültige Version, `o` nimmt die andere, `d` zeigt die Unterschiede, `s` überspringt die Datei, `q` hört auf. Geht es nur um einen Ordner, nimm `--under Invoices/` statt `--all`. `--keep copy` nimmt die andere Version. Alle Einzelheiten: [Konflikte](../operation.de.md#56-konflikte).

## So liegen die Dateien im Ordner

Die gültige Version hat den normalen Namen, zum Beispiel `offer.md`. Die andere liegt daneben und hat einen langen Namen, zum Beispiel `offer.sync-conflict-20261230-205751-LRVCJKQ.md`. Als gültig nimmt blackup die zuletzt geänderte. Das muss nicht die bessere sein.

Der letzte Teil des langen Namens ist **nicht** das Gerät, von dem die andere Version stammt. Richte dich nach Datum und Inhalt.

## Was schiefgehen kann

- **Du hast die falsche Version gewählt.** Klicke in der Zeile, die nach deiner Wahl erscheint, auf "Die frühere Version ansehen", oder öffne den Reiter "Frühere Versionen" und hol sie zurück: [Eine ältere Version einer Datei holen](older-version.de.md).
- **"Nicht erledigt: seit dem Auflisten geändert".** Jemand hat die Datei gerade gespeichert. Schau sie noch einmal an und wähle neu.
- **Dieselbe Datei hat immer wieder einen Konflikt.** Sie ist auf zwei Geräten offen, oder ein Programm schreibt ständig hinein. Schliesse sie auf einem Gerät. Gehört sie zu einem Programm, [synchronisiere sie nicht](ignored-files.de.md).
- **Es erscheinen Dateien unter `.git`.** Das sind interne Dateien von Git, einem Werkzeug für Programmierer. Klicke auf "Auf diesem Gerät setzen", wenn das Fenster es anbietet, und mach das auf jedem Gerät. Auf der Kommandozeile: `blackup device git-settings --apply`. Behalte bei `.git/index` die gültige Version. Sei bei anderen Dateien unter `.git` vorsichtig: Eine falsche Wahl kann Commits unsichtbar machen.
- **"Die Synchronisation ist pausiert".** Klicke zuerst auf "Fortsetzen". Zum Wählen braucht es die Verbindung zu den anderen Geräten.
