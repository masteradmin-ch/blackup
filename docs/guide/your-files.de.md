# Was mit deinen Dateien passiert

*English: [your-files.md](your-files.md)*

Lies das, bevor du wichtige Dateien in einen Pool legst. Hier steht, wann Dateien zusammengeführt, ersetzt oder gelöscht werden und wo dich das etwas kosten kann.

## Die Regel

Alle Geräte in einem Pool sollen dieselben Dateien haben. Was du auf einem Gerät tust, macht blackup auf allen anderen nach:

| Das tust du auf dem Laptop | Das passiert auf dem Desktop | Der alte Inhalt bleibt |
|---|---|---|
| eine Datei anlegen | die Datei erscheint | (es gibt keinen) |
| eine Datei ändern | die Datei wird ersetzt | auf dem Desktop, 7 Tage |
| eine Datei löschen | die Datei wird gelöscht | auf dem Desktop, 7 Tage |
| eine Datei oder einen Ordner umbenennen oder verschieben | dort passiert dasselbe | der Inhalt bleibt derselbe; [ignorierte Dateien](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst) im Ordner werden auf dem Desktop eine Zeit lang beiseitegelegt, normalerweise 7 Tage |

Schau auf die letzte Spalte. **Was du auf deinem eigenen Gerät änderst oder löschst, bewahrt dieses Gerät nicht auf.** Die anderen Geräte tun es, denn für sie kommt die Änderung von aussen. Such eine gelöschte Datei also auf einem anderen Gerät oder auf dem Hub.

Aufbewahrte Versionen liegen im versteckten Ordner `.stversions` im Ordner des Pools. Im Fenster siehst du sie unter "Frühere Versionen", siehe [Eine gelöschte Datei finden](deleted-file.de.md). Wie viele Tage sie bleiben, stellst du auf jedem Gerät einzeln ein: [Woher die Versionen kommen](where-versions-come-from.de.md).

## Wenn du mit einem Ordner beitrittst, der nicht leer ist

Du kannst einem Pool mit einem Ordner beitreten, in dem schon Dateien liegen. Der Beitritt löscht nichts. blackup führt beide Seiten zusammen, Datei für Datei:

- **Eine Datei gibt es nur im Pool:** Sie kommt auf dieses Gerät.
- **Eine Datei gibt es nur hier:** Sie geht auf alle anderen Geräte.
- **Eine Datei ist auf beiden Seiten gleich:** Es passiert nichts.
- **Eine Datei ist verschieden:** Beide Versionen bleiben. Die zuletzt geänderte behält den Namen. Die andere liegt daneben, mit `sync-conflict` im Namen, und zwar auf allen Geräten. Du entscheidest dann: [Eine Datei, zwei Versionen](conflicts.de.md).

Das hat eine Folge, die viele überrascht: **Längst gelöschte Dateien kommen zurück**, wenn sie im Ordner des neuen Geräts noch liegen. blackup kann nicht wissen, dass du sie nicht mehr willst. Ist der Ordner auf dem neuen Gerät nur eine alte Kopie, tritt lieber mit einem leeren Ordner bei.

Mit einem Klick rückgängig machen lässt sich das nicht. Bist du unsicher, kopiere den Ordner vorher an einen anderen Ort.

## Wenn zwei Geräte dieselbe Datei ändern

Ändern zwei Geräte dieselbe Datei, bevor sie sich ausgetauscht haben, wirft blackup keine der beiden Versionen weg. Du wählst später: [Eine Datei, zwei Versionen](conflicts.de.md).

Texte führt blackup nicht zusammen. Schreiben zwei Personen gleichzeitig im selben Dokument, gibt es zwei Versionen.

## Wo du etwas verlieren kannst

- **Du löschst Dateien auf einem Gerät, um dort Platz zu schaffen.** Dann sind sie auf allen Geräten gelöscht. Soll ein Gerät die Dateien nicht mehr haben, [verlasse dort zuerst den Pool](pool-devices.de.md#einen-pool-verlassen).
- **Du löschst eine Datei, und eine Woche lang merkt es niemand.** Dann ist sie auf allen Geräten weg. Nur ein Hub mit Backups hat sie noch.
- **Eine Datei wird mehrmals überschrieben, während das andere Gerät aus ist.** Das andere Gerät erhält nur den letzten Inhalt. Was dazwischen war, sieht es nie.
- **Eine ignorierte Datei liegt in einem Ordner, den du auf einem anderen Gerät löschst, umbenennst oder verschiebst.** Dann legt das Gerät, auf dem sie liegt, sie beiseite, bewahrt sie eine Zeit lang auf, normalerweise 7 Tage, und löscht sie dann. Der Hinweis unter "Meldungen" ist leicht zu übersehen, und die Datei ist in keinem Backup. Geräte mit Version 0.8.0 oder älter löschen sie sofort. Siehe [Dateien, die nicht synchronisiert werden](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst).
- **Die Anzahl Tage steht auf 0.** Dann sind ersetzte und gelöschte Dateien sofort weg. Nur beiseitegelegte ignorierte Dateien bleiben trotzdem 7 Tage.
- **Alle Geräte stehen am selben Ort.** Ein Brand oder ein Diebstahl trifft sie alle.

Für sich allein ist blackup also kein Backup. Dazu wird es mit einem [Hub, der Backups macht](turn-on-backups.de.md).

## Was privat bleibt

- Die Verbindungen zwischen deinen Geräten sind verschlüsselt.
- Wer den Einladungscode hat, bekommt alle Dateien, solange der Pool offen ist. [Schliesse den Pool](second-device.de.md#den-pool-schliessen-wenn-alle-drin-sind), wenn alle deine Geräte drin sind.
- Auf jedem Gerät, auch auf einem Hub, liegen die Dateien unverschlüsselt. Wer das Gerät benutzen kann, kann sie lesen.

## Wenn ein Gerät geht

Verlässt ein Gerät einen Pool oder wird es entfernt, bleiben die Dateien in seinem Ordner. Nur das Synchronisieren hört auf. Siehe [Geräte in einem Pool](pool-devices.de.md).

## Was schiefgehen kann

- **Eine Datei kommt nicht an.** Vielleicht steht sie auf der Ignorierliste, oder sie wird noch übertragen: [Was passiert ist, was fehlt](activity.de.md).
- **Du hast aus Versehen etwas gelöscht.** Warte nicht. Geh an ein anderes Gerät und [hol es zurück](deleted-file.de.md).
- **Du bist mit dem falschen Ordner beigetreten.** [Verlasse den Pool](pool-devices.de.md) auf diesem Gerät sofort. Was schon angekommen ist, bleibt auf beiden Seiten, und du musst es von Hand löschen.
