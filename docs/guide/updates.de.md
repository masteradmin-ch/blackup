# Updates

*English: [updates.md](updates.md)*

Das brauchst du, wenn die Übersicht sagt "Version … ist verfügbar". Ein Update dauert etwa eine Minute und lässt deine Dateien in Ruhe.

[Film: Ein Update installieren](https://blackup.app/films/de/update.mp4)

Im Film meldet die Übersicht eine neue Version. Nach "Jetzt aktualisieren" zeigt das Fenster einen Schritt nach dem anderen. Am Schluss sagt es, dass die neue Version installiert ist, und "Fenster neu starten" bringt das neue Fenster.

## Im Fenster

1. Klicke in der Übersicht auf "Jetzt aktualisieren". Denselben Knopf findest du unter "Einstellungen" im Teil "Updates".
2. Warte. Du siehst die Schritte, zum Beispiel "Wird heruntergeladen…" und "blackup wird neu gestartet…". Du darfst das Fenster schliessen, das Update läuft weiter.
3. Steht "blackup … ist installiert" da, klicke auf "Fenster neu starten". Bis dahin siehst du noch das alte Fenster.

Während blackup neu startet, pausiert die Synchronisation kurz. **Läuft die neue Version nicht, kommt die alte von selbst zurück**, und das Fenster nennt den Grund.

Einmal am Tag sucht blackup nach einer neuen Version. Willst du gleich nachsehen, klicke unter "Einstellungen" auf "Jetzt prüfen". Dort schaltest du die tägliche Suche mit "Einmal am Tag nach einer neuen Version suchen" auch aus. blackup fragt GitHub, wo seine Versionen veröffentlicht werden. Über dein Gerät sendet es nichts, aber wie bei jedem Besuch einer Website sieht GitHub deine Internetadresse.

## Auf der Kommandozeile

```bash
blackup update                       # fragt, dann installiert es die neueste Version
blackup update --yes                 # fragt nicht
blackup update --check               # schaut nur nach
blackup update --auto-check off      # schaltet die tägliche Suche aus (oder: on)
blackup version                      # welche Version ist installiert?
```

## Mehrere Geräte

Aktualisiere eines nach dem anderen. Geräte mit verschiedenen Versionen synchronisieren in der Zwischenzeit weiter miteinander. Hast du einen Hub, kommt er **zuerst** dran. Er wird anders aktualisiert: [Mehrere Geräte aktualisieren](update-several-devices.de.md).

Syncthing ist ein eigenes Programm. blackup aktualisiert es nicht. Es bekommt seine Updates zusammen mit dem Rest deines Systems, zum Beispiel mit `sudo dnf upgrade` oder `sudo apt-get upgrade`.

## Was schiefgehen kann

- **"Das Update hat nicht geklappt".** Der Grund steht darunter. Oft war die Internetverbindung unterbrochen. Klicke auf "Noch einmal versuchen".
- **"Diese Installation wird mit … aktualisiert".** Dieses blackup wurde auf andere Art eingerichtet, zum Beispiel als Hub. Das Fenster sagt, wie du es aktualisierst.
- **Der Computer ging mitten im Update aus.** Führe `blackup update` noch einmal aus. Es bringt das Update zu Ende oder geht auf die alte Version zurück.
- **"blackup ist älter als dieses Fenster"** oder `the running daemon is older; restart it`. Die neuen Dateien sind da, aber das alte Programm läuft noch. Melde dich ab und wieder an, oder führe `systemctl --user restart blackup` aus.
- **Du willst zu einer älteren Version zurück.** Dafür gibt es keinen Knopf. Siehe [Zurückgehen oder deinstallieren](go-back-or-uninstall.de.md).
- **Du hast eine Version vor 0.6.** Sie hat kein "Jetzt aktualisieren". Führe das [Installationsskript](install.de.md#2-blackup-installieren) noch einmal aus. Pools und Einstellungen bleiben.
