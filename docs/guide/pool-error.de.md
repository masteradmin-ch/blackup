# Ein Pool zeigt einen Fehler

*English: [pool-error.md](pool-error.md)*

Das brauchst du, wenn ein Pool "Ordnerfehler" oder "Vielleicht entfernt" zeigt oder in der Übersicht steht, dass mit ihm etwas nicht stimmt.

Solange der Fehler da ist, rührt blackup die Dateien dieses Pools nicht an. Die anderen Pools laufen weiter. Es gibt eine Ausnahme: Bleibt nur ein gelöschter Ordner stehen, läuft auch der Rest des Pools weiter.

## Die Meldung ansehen

1. Öffne im Fenster den Pool. Die Meldung steht oben, zum Beispiel "Ordnerfehler: folder path missing".
2. Oder im Terminal: `blackup status`. Dort steht sie unter der Tabelle bei "Problems:".

## Was steht da?

| Meldung | Was sie heisst | Was tun |
|---|---|---|
| `folder path missing` | Der Ordner des Pools ist nicht da. Meist ist seine Platte nicht angeschlossen. | Schliess die Platte an. blackup merkt es von selbst, manchmal erst nach einigen Minuten. Hast du den Ordner verschoben oder umbenannt, mach das rückgängig. |
| `folder marker missing` | Der Ordner ist da, aber der versteckte Ordner `.stfolder` darin fehlt. Daran erkennt blackup, dass es der richtige Ordner ist und nicht eine leere Stelle, wo eine Platte sein sollte. | Prüfe, ob alle deine Dateien da sind. Wenn ja, leg ihn wieder an: `mkdir /home/you/documents/.stfolder`. **Fehlen Dateien, leg ihn nicht an:** Sie würden auf allen Geräten gelöscht. Verlasse stattdessen den Pool auf diesem Gerät und tritt wieder bei. |
| etwas mit `permission denied` | blackup darf dort nicht lesen oder schreiben. | Gib den Ordner wieder deinem Benutzer: `sudo chown -R "$USER" /home/you/documents` |
| etwas mit `insufficient space` oder `no space left` | Die Platte ist voll. | Schaff Platz. Danach geht es von selbst weiter. |
| `pool paused: …` | Der Ordner liegt jetzt in einem anderen Pool oder an einem geschützten Ort, zum Beispiel weil eine Verknüpfung geändert wurde. | Mach diese Änderung rückgängig. Der Pool läuft von selbst weiter. |
| `cannot keep ignored files of …`, `… was deleted on another device but stays here …` oder `files that were moved aside …` | Ein Ordner wurde auf einem anderen Gerät gelöscht, und ignorierte Dateien darin sind hier im Weg. | [Ein gelöschter Ordner bleibt stehen](states-and-messages.de.md#ein-gelöschter-ordner-bleibt-stehen) |
| `cannot read pool ledger; …` oder `stored invite is unreadable; …` | Die Liste der Geräte im Pool ist nicht vollständig angekommen. | Schalte ein anderes Gerät des Pools ein und warte. Bleibt es so, schau ins [Log](something-is-wrong.de.md#das-log). |
| `own pool log is missing or behind, appends are refused: …` | Eine Datei mit blackups eigenen Notizen wurde gelöscht oder ist zu alt. | Verlasse den Pool und tritt mit einem neuen Code wieder bei. Deine Dateien bleiben. Der sorgfältige Weg ohne Verlassen steht unter [Betrieb, vollständig](../operation.de.md#55-ein-pool-zeigt-einen-fehler). |

## "Vielleicht entfernt"

Ein anderes Gerät sagt, dieses hier sei aus dem Pool entfernt worden, aber es ist noch nicht sicher. Bis dahin wird hier nichts synchronisiert.

1. Warte, bis die anderen Geräte online sind. Dann bestätigt es sich oder fällt weg, von selbst.
2. War es ein Versehen und du bist entfernt, tritt mit einem neuen Code wieder bei, siehe [Ein zweites Gerät hinzufügen](second-device.de.md). Deine Dateien sind noch da.

Auf der Kommandozeile heisst dieser Zustand `removed (provisional)`.

## Was schiefgehen kann

- **Die Platte ist wieder angeschlossen, aber der Fehler bleibt.** Prüfe, ob der Ordner am selben Ort ist wie vorher: `blackup pool list` zeigt den Pfad. Führe dann `systemctl --user restart blackup` aus.
- **Leg den Ordner nie neu an, wenn die Platte fehlt.** Ein leerer Ordner an seiner Stelle, mit `.stfolder` darin, sieht aus, als hättest du alles gelöscht, und das ginge an alle Geräte. Ist es passiert: [Einen früheren Tag ansehen](earlier-day.de.md).
- **Der Fehler kommt immer wieder.** Schau ins [Log](something-is-wrong.de.md#das-log). Eine Platte, die von selbst verschwindet, geht vielleicht kaputt.
