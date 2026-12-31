# Mehrere Geräte aktualisieren

*English: [update-several-devices.md](update-several-devices.md)*

Das brauchst du, wenn es eine neue Version gibt und du mehr als ein Gerät hast, vor allem mit einem Hub.

## Die Reihenfolge

1. **Zuerst der Hub**, falls du einen hast. Manche Funktionen der Geräte brauchen einen Hub, der sie kennt.
2. **Dann die anderen Geräte, eines nach dem anderen.** Prüfe jedes, bevor du weitergehst.

Geräte mit verschiedenen Versionen synchronisieren weiter miteinander, meistens eilt es also nicht.

**Kommst du von 0.8.0 oder älter? Dann aktualisiere alle Geräte am selben Tag.** Seit Version 0.8.1 bleiben [ignorierte Dateien](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst) eine Zeit lang erhalten, wenn ihr Ordner auf einem anderen Gerät gelöscht wird. Jedes Gerät schützt nur seine eigenen Dateien, und erst, wenn es selbst aktualisiert ist. Bis dahin löscht es sie weiterhin endgültig.

## Den Hub aktualisieren

Den Hub aktualisierst du nicht im Fenster und nicht mit `blackup update`, sondern von dem Computer aus, von dem du ihn eingerichtet hast. Dort brauchst du die Kopie des Quellcodes (`git clone`) von damals und Go. In diesem Ordner, mit der Nummer der neuen Version:

```bash
git fetch --tags
git checkout v0.8.0
scripts/hub/setup.sh blackup@hub.example.org --name home-server
git checkout main
```

Nimm dieselbe Adresse und dieselben Optionen wie beim ersten Mal. Seit Version 0.8.1 darfst du `--name` weglassen: Der Hub behält seinen Namen. Eine ältere Version nennt ihn wieder `hub`. Die Einstellungen und die Pools des Hubs bleiben.

Mehr: [Den Hub pflegen](look-after-the-hub.de.md).

## Die anderen Geräte aktualisieren

Auf jedem Gerät:

1. Klicke in der Übersicht auf "Jetzt aktualisieren", oder führe im Terminal `blackup update` aus.
2. Ist es fertig, klicke auf "Fenster neu starten".
3. Prüfe, ob alles geht. In der Übersicht sollte "Alles in Ordnung" stehen.

Auf der Kommandozeile prüfst du es so:

```bash
blackup version
blackup status
```

Dann kommt das nächste Gerät dran. Einzelheiten: [Updates](updates.de.md).

## Was schiefgehen kann

- **"the hub runs an older blackup without this feature; update blackup on the hub".** Aktualisiere den Hub. Bis dahin fehlt nur diese eine Funktion, synchronisiert wird weiter.
- **Der Reiter "Frühere Versionen" sagt, dass auf dem Hub ein älteres blackup läuft.** Auch hier: Aktualisiere den Hub.
- **Der Hub zeigt danach immer noch die alte Version.** `setup.sh` installiert, was in deinem Ordner liegt. Du hast vorher nicht mit `git checkout` auf die neue Version gewechselt.
- **Auf einem Gerät gibt es einen Fehler.** Lass die anderen vorerst auf der alten Version. Auf diesem Gerät kommt die alte von selbst zurück, siehe [Updates](updates.de.md#was-schiefgehen-kann).
