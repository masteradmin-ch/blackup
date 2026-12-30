# Brauche ich einen Hub?

*English: [need-a-hub.md](need-a-hub.md)*

Diese Seite brauchst du, wenn blackup deine Geräte schon synchronisiert und du dich fragst, ob sich ein weiteres lohnt, das immer läuft.

Ein Hub ist ein gewöhnliches Gerät in deinen Pools, das immer eingeschaltet ist: ein kleiner gemieteter Server oder ein Computer zuhause. blackup funktioniert auch ohne.

## Was ein Hub ändert

| | Ohne Hub | Mit Hub |
|---|---|---|
| Zwei Geräte gleichen sich ab | nur, solange beide an sind | auch nacheinander; der Hub gibt Änderungen weiter |
| Zu einem früheren Tag zurückgehen | nein | ja, wenn der Hub Backups macht |
| Alle deine Geräte sind verloren | die Dateien sind weg | die Dateien sind auf dem Hub und im Backup |
| Worum du dich kümmern musst | nichts | einen Server: Updates, Speicherplatz, ein Konto für das Backup |

Du brauchst wahrscheinlich einen, wenn deine Geräte selten gleichzeitig an sind oder wenn die Dateien wichtig sind und es sonst kein Backup gibt.

Du brauchst wahrscheinlich keinen, wenn deine Geräte oft zusammen laufen und du die Dateien schon anders sicherst.

## Das solltest du vorher wissen

- **Der Hub kann alles lesen.** Deine Dateien liegen dort unverschlüsselt, wie auf deinen anderen Geräten. Wer den Hub in der Hand hat, bei einem gemieteten Server auch der Anbieter, kann sie lesen und Geräte aufnehmen oder entfernen. Nimm nur eine Maschine, der du vertraust. Es muss nicht jeder Pool auf den Hub: Du entscheidest für jeden einzeln.
- **Synchronisieren ist kein Backup.** Löschst du eine Datei, ist sie auch auf dem Hub gelöscht. Erst das Backup, eine getrennte Kopie an einem anderen Ort, schützt vor Fehlern und verlorenen Geräten.
- **Das Backup selbst ist verschlüsselt.** Wer den Speicherplatz betreibt, kann es nicht lesen. Der Hub kennt aber den Schlüssel. Wer den Hub in der Hand hat, kann also auch das Backup lesen und löschen.
- **Backups sind nur mit einer Hetzner Storage Box getestet.** Das ist gemieteter Speicherplatz im Internet. Andere Orte gehen vielleicht, aber niemand hat es ausprobiert, und das Einrichtungsskript kennt nur diesen.

## Was du für einen Hub brauchst

- Einen Computer mit Linux (64 Bit, Intel oder AMD) und systemd, der immer läuft und genug Platz für alle Pools hat, die darauf sollen.
- Ein Konto darauf, das `sudo` ohne Passwort darf. Das brauchst du nur einmal.
- Für Backups: eine Hetzner Storage Box.
- Etwas Übung im Terminal. Der Hub wird auf der Kommandozeile eingerichtet; im Fenster geht das nicht.

Ein Computer zuhause geht auch. Unterwegs erreichen ihn deine Geräte dann über Vermittlungsserver, das ist langsamer. Um unterwegs Versionen von ihm zu holen, brauchst du ausserdem SSH-Zugang nach Hause.

## Weiter

[Einen Hub einrichten](set-up-a-hub.de.md), danach [Backups einschalten](turn-on-backups.de.md). Wenn du dich dagegen entscheidest: [Ohne den Hub](without-the-hub.de.md) sagt, was dir bleibt.
