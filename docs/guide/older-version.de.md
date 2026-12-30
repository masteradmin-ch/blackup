# Eine ältere Version einer Datei holen

*English: [older-version.md](older-version.md)*

Das brauchst du, wenn es eine Datei noch gibt, sie gestern aber besser war: überschrieben, kaputt oder mit falschem Inhalt gespeichert.

## Die Version finden

1. Öffne den Pool und wähle den Reiter "Frühere Versionen".
2. Geh zur Datei, oder tippe einen Teil ihres Namens in "Im ganzen Pool suchen".
3. Klicke auf den Dateinamen oder in der Zeile auf "Verlauf".
4. Jede Zeile ist eine Version: wann sie geändert wurde, wie gross sie ist und wo sie liegt.

Was in einer alten Version steht, zeigt das Fenster nicht. Um es zu sehen, hol dir eine Kopie und öffne sie. Es gibt drei Wege, eine Version zurückzubekommen.

| Knopf | Was passiert | Wann er passt |
|---|---|---|
| "Als Kopie daneben" | Die alte Version erscheint im selben Ordner, mit dem Datum im Namen. Nichts wird ersetzt. | Du willst vergleichen oder bist nicht sicher. |
| "Zurücksetzen" | Die alte Version tritt an die Stelle der heutigen Datei, auf allen Geräten. | Du weisst, dass die alte die richtige ist. |
| "Woanders speichern…" | Die alte Version kommt in einen neuen Ordner an einem Ort deiner Wahl ausserhalb der Pools. | Nur dieses Gerät soll sie haben. |

## Eine Kopie daneben legen

[Film: Eine ältere Version neben die Datei legen](https://blackup.app/films/de/explorer-copy.mp4)

Der Film öffnet den Verlauf einer Tabelle und klickt bei einer älteren Version auf "Als Kopie daneben". Neben der ersten Datei erscheint eine zweite, mit dem Datum im Namen. Die heutige Datei bleibt unberührt.

Die Kopie ist eine normale Datei im Pool, deine anderen Geräte bekommen sie also auch. Lösche sie, wenn du sie nicht mehr brauchst.

## Die Datei zurücksetzen

[Film: Eine Datei auf eine ältere Version zurücksetzen](https://blackup.app/films/de/explorer-reset.mp4)

Der Film klickt bei einer älteren Version auf "Zurücksetzen". Eine Rückfrage sagt, was ersetzt wird und dass das danach auf allen Geräten im Pool gilt. Erst der zweite Klick auf "Zurücksetzen" verändert die Datei.

Was ersetzt wird, ist nicht verloren. Dieses Gerät behält es als frühere Version, normalerweise bis zu 7 Tage, kürzer, wenn sich die Datei oft ändert. Du findest es im selben Verlauf mit dem Vermerk "auf diesem Gerät".

## Woanders speichern

[Film: Eine ältere Version in einem anderen Ordner speichern](https://blackup.app/films/de/explorer-elsewhere.mp4)

Der Film klickt auf "Woanders speichern…" und wählt einen Ordner. blackup legt darin einen neuen Ordner für die Kopie an. Die Meldung am Schluss sagt, wo die Kopie liegt und wie sie heisst. Der Pool ändert sich nicht.

## Auf der Kommandozeile

```bash
blackup pool versions Documents budget-2026.ods                               # auflisten, jede mit einer ID
blackup pool restore Documents budget-2026.ods --at "yesterday 18:00" --beside    # als Kopie daneben
blackup pool restore Documents budget-2026.ods --at "yesterday 18:00" --in-place  # die Datei zurücksetzen
blackup pool restore Documents budget-2026.ods --at "yesterday 18:00" --to ~/alt  # in einen anderen Ordner
```

Mit `--dry-run` siehst du, was passieren würde, ohne dass sich etwas ändert. Statt `--at` kannst du mit `--version` eine bestimmte Version aus der Liste nennen. Mehr dazu unter [Auf der Kommandozeile](versions-command-line.de.md).

## Was schiefgehen kann

- **"Die Datei ist schon so, wie sie damals war. Es gibt nichts zurückzusetzen."** Die gewählte Version hat denselben Inhalt wie die heutige Datei. Nimm eine ältere.
- **"Dieser Ordner gehört zu einem Pool. Wähle einen anderen: …"** "Woanders speichern…" braucht einen Ordner ausserhalb aller Pools. Soll die Kopie im Pool liegen, nimm "Als Kopie daneben".
- **"In diesem Pool läuft schon eine Wiederherstellung."** Warte, bis sie fertig ist, oder brich sie ab.
- **Die gesuchte Version fehlt.** Backups halten nicht jedes einzelne Speichern fest. Wurde eine Datei zwischen zwei Backups zehnmal geändert, ist nur der letzte Stand im Backup. Siehe [Woher die Versionen kommen](where-versions-come-from.de.md).
