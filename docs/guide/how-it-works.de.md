# In fünf Wörtern erklärt

*English: [how-it-works.md](how-it-works.md)*

Lies das zuerst: Mit fünf Wörtern verstehst du alle anderen Seiten und alles, was im Fenster steht.

blackup hält Ordner auf deinen eigenen Linux-Geräten auf gleichem Stand. Du änderst eine Datei auf dem Laptop, und kurz darauf hat auch der Desktop die Änderung. Die Dateien gehen direkt von Gerät zu Gerät. Kein Cloud-Dienst speichert sie.

## Die fünf Wörter

**Pool.** Ein Ordner, den mehrere Geräte auf gleichem Stand halten. Der Pool hat einen Namen, zum Beispiel Documents. Auf jedem Gerät ist er ein gewöhnlicher Ordner, und er darf überall an einem anderen Ort liegen: auf dem einen `/home/you/Documents`, auf dem anderen `/home/you/work/docs`. Ein Gerät kann in vielen Pools sein.

**Gerät.** Ein Computer, auf dem blackup läuft. Alle Geräte in einem Pool haben dieselben Rechte: Jedes kann Dateien ändern, ein weiteres Gerät einladen oder eines entfernen. Ein Hauptgerät gibt es nicht.

**Einladungscode.** Der Schlüssel zu einem Pool, ein langer Text, der mit `BLK1-` beginnt. Du erhältst ihn, wenn du einen Pool anlegst, und gibst ihn auf dem nächsten Gerät ein. Wer den Code hat, kann beitreten, solange der Pool für neue Geräte offen ist. Verschicke ihn deshalb nur privat.

**Hub.** Ein Gerät, das immer läuft, meist ein kleiner gemieteter Server. Du brauchst keinen. Er hilft auf zwei Arten: Geräte, die nie gleichzeitig an sind, tauschen ihre Änderungen über ihn aus, und er kann verschlüsselte Backups machen. Auf dem Hub liegen die Dateien seiner Pools unverschlüsselt. Er muss also ein Computer sein, dem du vertraust. Mehr dazu: [Brauche ich einen Hub?](need-a-hub.de.md)

**Version.** Ein früherer Inhalt einer Datei. Kommt eine Änderung von einem anderen Gerät, legt blackup die ersetzte oder gelöschte Datei 7 Tage lang beiseite. Ein Hub mit Backups behält Versionen viel länger. Aus diesen Versionen [holst du Dateien zurück](deleted-file.de.md).

## Ein Beispiel

Du hast einen Laptop und einen Desktop.

1. Auf dem Laptop legst du aus deinem Ordner den Pool Documents an. Du erhältst einen Einladungscode.
2. Auf dem Desktop trittst du mit diesem Code bei und wählst dort einen Ordner.
3. Beide Ordner haben jetzt dieselben Dateien. Änderst du auf einem Gerät etwas, zieht das andere nach.
4. Ist der Desktop aus? Dann wartet der Laptop. Die Änderungen gehen hinüber, sobald beide gleichzeitig an sind.

## Was blackup nicht ist

- **Für sich allein kein Backup.** Löschst du eine Datei, ist sie auf allen Geräten gelöscht. Lies [Was mit deinen Dateien passiert](your-files.de.md), bevor du blackup für wichtige Dateien verwendest.
- **Kein Cloud-Speicher.** Es gibt keine Website mit deinen Dateien und keinen Link, den du anderen schicken kannst.
- **Nicht für Windows, macOS oder Handys.** blackup läuft auf Linux.

## Was im Innern arbeitet

Das Übertragen erledigt [Syncthing](https://syncthing.net), ein freies Programm zum Synchronisieren von Ordnern. blackup startet sein eigenes Syncthing und kümmert sich darum. Verwendest du selbst schon Syncthing, lässt blackup deines in Ruhe.

Die Verbindungen zwischen deinen Geräten sind verschlüsselt. Um sich übers Internet zu finden, nutzen sie die öffentlichen Server des Syncthing-Projekts. Diese sehen die Adresse deines Geräts, aber nicht deine Dateien. Geht keine direkte Verbindung, laufen die verschlüsselten Daten über einen Vermittlungsserver (Relay) desselben Projekts.

Weiter: [Installieren](install.de.md)
