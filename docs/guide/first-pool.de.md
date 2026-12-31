# Dein erster Pool

*English: [first-pool.md](first-pool.md)*

Das brauchst du, wenn blackup [installiert](install.de.md) ist und du den ersten Ordner teilen willst. Ein Pool ist ein Ordner, den deine Geräte auf gleichem Stand halten.

[Film: Den ersten Pool anlegen](https://blackup.app/films/de/first-pool.mp4)

Im Film sagt die Übersicht "Noch keine Pools." Nach einem Klick auf "Pool anlegen" werden zwei Felder ausgefüllt: der Name Documents und der Ordner. Das Häkchen bei "Dieser Ordner enthält Softwareprojekte" bleibt weg, weil keine darin liegen. Ein zweiter Klick auf "Pool anlegen", und es erscheint der Einladungscode für die anderen Geräte.

## Im Fenster

1. Öffne blackup. Klicke in der Übersicht auf "Pool anlegen". Hast du schon einen Pool, klicke links auf "Pool hinzufügen" und dann auf "Neuen Pool anlegen".
2. Gib einen "Name" ein, zum Beispiel Documents. Ihn sehen alle Geräte.
3. Gib bei "Ordner" den Pfad ein, zum Beispiel `/home/you/Documents`, oder klicke auf "Auswählen…" und suche ihn aus. Der Ordner darf schon Dateien enthalten. Gibt es ihn nicht, legt blackup ihn an.
4. Setze das Häkchen bei "Dieser Ordner enthält Softwareprojekte" nur, wenn das stimmt. Dann werden Ordner namens `build`, `dist` und `target` nicht synchronisiert.
5. Klicke auf "Pool anlegen".
6. Die Seite "Zu Documents einladen" zeigt den Einladungscode. Klicke auf "Code kopieren".

[Film: Den Einladungscode kopieren](https://blackup.app/films/de/copy-code.mp4)

Der Film zeigt den letzten Schritt: ein Klick auf "Code kopieren", und das Fenster sagt "Kopiert. Die Zwischenablage wird in 60 Sekunden geleert."

Bring den Code jetzt auf dein zweites Gerät: [Ein zweites Gerät hinzufügen](second-device.de.md).

Du findest den Code jederzeit wieder: Öffne links den Pool und klicke auf "Gerät einladen".

**Behandle den Code wie einen Schlüssel.** Wer ihn hat, kann beitreten und erhält alle Dateien des Pools, solange der Pool offen ist. Schick ihn dir auf einem privaten Weg, zum Beispiel mit einem verschlüsselten Messenger oder über deinen Passwortmanager.

## Auf der Kommandozeile

```bash
blackup pool create Documents --path ~/Documents
blackup pool invite Documents                      # zeigt den Code noch einmal
```

Der erste Befehl legt den Pool an und gibt den Einladungscode aus. Enthält der Ordner Softwareprojekte, hänge `--software` an: Dann werden Ordner namens `build`, `dist` und `target` nicht synchronisiert. Auf einem deutschsprachigen System heisst der Ordner meist `~/Dokumente`.

## Welcher Ordner eignet sich?

Nimm einen Ordner mit Dateien, an denen du selbst arbeitest: Dokumente, Fotos, Projekte. Fang mit etwas Kleinem an und lies [Was mit deinen Dateien passiert](your-files.de.md), bevor du Wichtiges hinzufügst.

Nicht in einen Pool gehören:

- **Dein ganzer persönlicher Ordner.** blackup lehnt ihn ab, ebenso Systemordner wie `/etc`. Programme schreiben dort ständig ihre eigenen Daten.
- **Datenbanken und virtuelle Maschinen, die laufen.** Ihre Dateien ändern sich dauernd und passen nur alle zusammen. Die Kopie auf dem anderen Gerät wäre unbrauchbar.
- **Ordner, in denen ein Programm seine eigenen Daten hält**, etwa das Profil eines Browsers. Läuft das Programm auf zwei Geräten, ändern beide dieselben Dateien.
- **Ein Ordner, den schon ein anderer Dienst synchronisiert**, etwa Nextcloud, Dropbox oder dein eigenes Syncthing. Die beiden würden gegeneinander arbeiten.

Einige Namen sind von Anfang an ausgenommen, zum Beispiel `node_modules` und `.cache`. Was darin liegt, können Programme jederzeit neu anlegen. Die ganze Liste, und wie du sie änderst: [Dateien, die nicht synchronisiert werden](ignored-files.de.md).

## Was schiefgehen kann

Fehlermeldungen von blackup selbst sind englisch, auch im deutschen Fenster.

- **"path is not allowed as a pool folder".** Du hast deinen persönlichen Ordner, einen Systemordner oder einen Ordner von blackup selbst gewählt. Nimm einen Ordner innerhalb deines persönlichen Ordners.
- **"path is inside pool …"** oder **"contains pool".** Ein Pool kann nicht in einem anderen liegen. Nimm einen Ordner ausserhalb davon.
- **"a pool named … already exists on this device".** Wähle einen anderen Namen.
- **"it looks like a pool ID".** Ein Name darf nicht aus genau 16 Zeichen bestehen, die alle Kleinbuchstaben oder Ziffern von 2 bis 7 sind. Füge einen Grossbuchstaben oder ein Leerzeichen ein.
- **"path is not writable".** Der Ordner gehört einem anderen Benutzer, zum Beispiel dem Administrator.
- **"Die Synchronisation ist pausiert".** Klicke zuerst auf "Fortsetzen", siehe [Pause](pause.de.md).
