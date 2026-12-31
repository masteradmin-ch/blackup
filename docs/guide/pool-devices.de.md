# Geräte in einem Pool

*English: [pool-devices.md](pool-devices.md)*

Das brauchst du, wenn ein Gerät dazukommen soll, verloren ging, verkauft wurde oder einen Pool nicht mehr braucht.

Die Geräte eines Pools siehst du auf seiner Seite im Reiter "Geräte". Jedes hat eine Zeile mit seinem Stand und, wenn es offline ist, der Zeit, zu der es zuletzt gesehen wurde. Alle Geräte haben dieselben Rechte. Jedes kann also ein anderes entfernen.

## Ein weiteres Gerät aufnehmen

Öffne den Pool. Steht oben "Geschlossen für neue Geräte", klicke im Reiter "Einstellungen" auf "Pool öffnen". Folge dann [Ein zweites Gerät hinzufügen](second-device.de.md). Schliesse den Pool danach wieder.

## Ein Gerät entfernen

Das brauchst du, wenn ein Gerät verloren ging oder gestohlen wurde oder du es nicht mehr hast.

[Film: Ein verlorenes Gerät entfernen](https://blackup.app/films/de/remove-device.mp4)

Im Film wird `desktop` aus dem Pool entfernt. Nach "Entfernen" fragt das Fenster nach, und "Gerät entfernen" bestätigt. Danach fehlt das Gerät in der Liste.

1. Öffne den Pool auf irgendeinem anderen Gerät und wähle den Reiter "Einstellungen".
2. Klicke unter "Gerät entfernen" neben dem Gerät auf "Entfernen".
3. Lies die Frage und klicke auf "Gerät entfernen".
4. Wiederhole das für jeden Pool, in dem das Gerät war.

Was dann passiert:

- Das Gerät bekommt nichts mehr aus diesem Pool und kann nichts mehr hineinschicken.
- **Seine Dateien bleiben darauf.** Auf einem verlorenen Gerät kann blackup nichts löschen. Ist es nicht verschlüsselt, kann der Finder die Dateien lesen.
- Der Einladungscode ändert sich, der alte gilt nicht mehr. Wer beitreten will, braucht den neuen.
- Durfte das Gerät von einem Hub wiederherstellen, nimm ihm auch dieses Recht: [Zugriff entziehen](../hub.de.md#84-zugriff-entziehen).

## Einen Pool verlassen

Das brauchst du, wenn dieses Gerät einen Pool nicht mehr synchronisieren soll. Die anderen machen ohne es weiter.

[Film: Einen Pool verlassen](https://blackup.app/films/de/leave-pool.mp4)

Im Film wird in den Einstellungen eines Pools auf "Pool verlassen" geklickt. Das Fenster fragt nach, "Verlassen" bestätigt, und es sagt "Dieses Gerät hat den Pool verlassen."

1. Öffne den Pool und wähle den Reiter "Einstellungen".
2. Klicke ganz unten auf "Pool verlassen".
3. Lies die Frage und klicke auf "Verlassen".

Der Ordner und seine Dateien bleiben hier, und auf den anderen Geräten wird nichts gelöscht. Ab jetzt ist der Ordner wieder ein gewöhnlicher. Brauchst du ihn nicht mehr, kannst du ihn löschen. Die anderen betrifft das nicht mehr. Auch [beiseitegelegte ignorierte Dateien](ignored-files.de.md#wo-die-dateien-sind-und-wie-lange) bleiben, im versteckten Ordner `.stversions/.blackup-ignored`, aber der Hinweis darauf verschwindet und blackup löscht sie nicht mehr. Vorher aber:

- Warte, bis das Fenster sagt "Dieses Gerät hat den Pool verlassen."
- Vergewissere dich, dass ein anderes Gerät wirklich alles hat. **Schau das vor dem Verlassen nach:** In der Übersicht muss ein anderes Gerät in diesem Pool "Aktuell" sein. Sonst gibt es deine neuesten Änderungen nur hier.

Warst du das letzte Gerät, gibt es den Pool nicht mehr, und dieser Ordner ist der einzige, der bleibt. Die Dateien sind weiterhin darin.

Mit dem Einladungscode kommst du jederzeit zurück. Die beiden Ordner werden dann [zusammengeführt](your-files.de.md#wenn-du-mit-einem-ordner-beitrittst-der-nicht-leer-ist).

## Auf der Kommandozeile

```bash
blackup pool show Documents              # die Geräte und ihr Stand
blackup pool open Documents              # neue Geräte hereinlassen
blackup pool close Documents             # keine neuen mehr
blackup pool remove Documents desktop
blackup pool leave Documents
```

`remove` und `leave` fragen nach, wenn du sie im Terminal eingibst. Antworte mit `y`, um weiterzumachen; alles andere, auch nur Enter, ändert nichts. Mit `--yes` fragen sie nicht, zum Beispiel in einem Skript. Ohne Terminal und mit `--json` fragen sie nie.

## Was schiefgehen kann

- **Das entfernte Gerät zeigt "Entfernt" oder "Vielleicht entfernt".** Das ist richtig so. "Vielleicht" heisst, dass ein anderes Gerät es gemeldet hat und es noch nicht sicher ist. Der Eintrag dort verschwindet mit "Pool verlassen".
- **Du hast das falsche Gerät entfernt.** Verlasse den Pool auf jenem Gerät und tritt mit dem neuen Code noch einmal bei.
- **"Verlässt" bleibt eine Weile stehen.** Dieses Gerät will einem anderen noch sagen, dass es geht. Das endet, sobald eines erreichbar ist, spätestens nach 7 Tagen.
- **Ein Gerät, das du nicht mehr benutzt, bleibt in der Liste.** Entferne es. Sonst steht es für immer als "Offline" da.
