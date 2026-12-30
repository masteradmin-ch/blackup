# Ein zweites Gerät hinzufügen

*English: [second-device.md](second-device.md)*

Das brauchst du, wenn du auf einem Gerät einen [Pool](first-pool.de.md) hast und dieselben Dateien auf einem anderen willst. Installiere blackup zuerst auf dem neuen Gerät, siehe [Installieren](install.de.md). Lass das erste Gerät eingeschaltet.

[Film: Auf dem zweiten Gerät beitreten](https://blackup.app/films/de/join.mp4)

Der Film zeigt das zweite Gerät. Nach "Pool beitreten" wird der Einladungscode eingefügt, und die Seite des Pools geht auf. Die Dateien kommen an, und der Stand wechselt zu "Aktuell".

## Im Fenster

Auf dem neuen Gerät:

1. Klicke in der Übersicht auf "Pool beitreten". Hat dieses Gerät schon einen Pool, klicke links auf "Pool hinzufügen" und dann auf "Mit einem Code beitreten".
2. Füge den Code bei "Einladungscode" ein. Du bekommst ihn auf dem ersten Gerät: Öffne dort den Pool und klicke auf "Gerät einladen".
3. Wähle den "Zielordner (optional)". Lässt du ihn leer, kommt der Pool nach `~/blackup/Documents`, also in einen Ordner mit dem Namen des Pools.
4. "Lokaler Name (optional)" brauchst du nur, wenn dieses Gerät schon einen Pool mit demselben Namen hat.
5. Klicke auf "Pool beitreten".

Die Seite des Pools geht auf. Zuerst steht dort "Tritt bei", dann "Überträgt" mit einem Prozentsatz, am Schluss "Aktuell". Der erste Kontakt dauert meist weniger als eine Minute, manchmal ein paar Minuten. Wie lange die Dateien brauchen, hängt von ihrer Grösse und deiner Verbindung ab.

**Enthält der Ordner schon Dateien?** Dann werden beide Seiten zusammengeführt. Gelöscht wird nichts, aber du solltest wissen, was passiert. Lies zuerst [Was mit deinen Dateien passiert](your-files.de.md#wenn-du-mit-einem-ordner-beitrittst-der-nicht-leer-ist).

## Den Pool schliessen, wenn alle drin sind

Solange der Pool offen ist, kann jeder beitreten, der an den Code kommt. Schliesse ihn darum, sobald alle deine Geräte drin sind. Das geht auf jedem von ihnen.

[Film: Den Pool für neue Geräte schliessen](https://blackup.app/films/de/close-pool.mp4)

Im Film wird im Pool der Reiter "Einstellungen" geöffnet. Ein Klick auf "Pool schliessen" genügt: Oben steht jetzt "Geschlossen für neue Geräte".

1. Öffne den Pool und wähle den Reiter "Einstellungen".
2. Klicke bei "Neue Geräte" auf "Pool schliessen".

Synchronisiert wird weiter wie bisher. Für ein weiteres Gerät öffnest du den Pool wieder mit "Pool öffnen". Der Code bleibt derselbe.

## Auf der Kommandozeile

Auf dem neuen Gerät:

```bash
blackup pool join - --path ~/Documents
blackup pool show Documents
```

Füge nach dem ersten Befehl den Code ein und drücke die Eingabetaste. Das `-` bedeutet, dass blackup den Code einliest. So landet er nicht in der Liste deiner getippten Befehle. Der zweite Befehl zeigt den Stand und alle Geräte.

Wenn alle drin sind, auf irgendeinem Gerät:

```bash
blackup pool close Documents
```

## Was schiefgehen kann

- **Es bleibt bei "Tritt bei".** Gerade ist kein Gerät des Pools erreichbar. Schalte eines ein und schau, ob blackup dort läuft und nicht pausiert ist. Der Beitritt geht dann von selbst zu Ende. Mehr: [Der Beitritt wird nicht fertig](joining-does-not-finish.de.md).
- **"Nicht aufgenommen".** Der Pool ist geschlossen, oder der Code ist alt. Alt wird ein Code, wenn ein Gerät aus dem Pool entfernt wird. Öffne den Pool auf dem ersten Gerät und warte 10 Minuten. Hilft das nicht, verlasse den Pool hier und tritt mit einem neuen Code noch einmal bei.
- **"exists and is not empty".** Du hast den Zielordner leer gelassen, und im Standardordner liegen schon Dateien. Gib den Ordner selbst ein. Dann entscheidest du bewusst, dass beide Seiten zusammengeführt werden.
- **"Ein Einladungscode beginnt mit BLK1-."** In der Zwischenablage war etwas anderes. Sie wird 60 Sekunden nach dem Kopieren des Codes geleert. Kopiere ihn noch einmal.
- **"invalid invite code".** Der Code wurde nicht vollständig kopiert.
- **Plötzlich haben einige Dateien zwei Versionen.** Sie waren auf beiden Geräten verschieden. Siehe [Eine Datei, zwei Versionen](conflicts.de.md).
