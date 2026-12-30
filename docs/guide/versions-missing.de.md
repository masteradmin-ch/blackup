# Frühere Versionen fehlen

*English: [versions-missing.md](versions-missing.md)*

Das brauchst du, wenn der Reiter "Frühere Versionen" einen Hinweis zeigt, keine früheren Tage anbietet oder die gesuchte Version nicht hat.

## Über der Liste steht ein Hinweis

| Hinweis | Was tun |
|---|---|
| "Es ist kein Hub eingerichtet" | Dieses Gerät kennt keinen Hub, du siehst also nur, was es selbst aufbewahrt hat. Hast du einen Hub: [Ein Gerät mit dem Hub verbinden](connect-to-hub.de.md). Wenn nicht: [Brauche ich einen Hub?](need-a-hub.de.md) |
| "Der Hub ist nicht erreichbar" | Siehe unten. |
| "Der Hub hat zu lange nicht geantwortet" | Er ist beschäftigt, oder die Verbindung ist langsam. Versuch es später. |
| "Auf dem Hub läuft ein älteres blackup" | Aktualisiere den Hub: [Den Hub pflegen](look-after-the-hub.de.md) |
| "Noch keine früheren Stände" | Von diesem Pool gibt es kein Backup. "Der Hub hat noch kein Backup dieses Pools." verschwindet nach dem ersten: [Backups einschalten](turn-on-backups.de.md) |
| "Diese Liste ist nicht vollständig" | Gleich nach einem Update oder Neustart ist das normal. Warte ein paar Minuten. Bleibt es so, siehe unten. |
| "Der Hub hat seine Liste nicht geschickt" oder "… seine neue Liste nicht geschickt" | Vielleicht ist er beschäftigt; blackup fragt von selbst wieder. Bleibt es so, schau hier und auf dem Hub ins [Log](something-is-wrong.de.md#das-log). |
| "Die Liste des Hubs ist nicht lesbar" | Dieses Gerät und der Hub haben zu verschiedene Versionen von blackup. Aktualisiere beide. |
| "Die Liste des Hubs ist zu gross" | Frag nach einer einzelnen Datei: `blackup pool versions Documents budget-2026.ods` |
| "Frühere Stände werden gesucht…" | Warte. Die Liste wird gerade geholt. |

Auf der Kommandozeile sagt `blackup pool browse` dasselbe in einer Zeile.

## Der Hub ist nicht erreichbar

Nach Versionen fragt blackup den Hub über SSH, nicht über die Verbindung zum Synchronisieren. Der Hub kann in der Übersicht also "Aktuell" sein und hier trotzdem nicht antworten. So findest du den Grund:

```bash
blackup backup status --via-hub
```

| Im Grund steht | Was tun |
|---|---|
| `Host key verification failed` | Dieses Gerät kennt den Hub noch nicht. Mach Schritt 1 von [Ein Gerät mit dem Hub verbinden](connect-to-hub.de.md). |
| `Permission denied` | Der Hub kennt den Schlüssel dieses Geräts nicht. Mach Schritt 3 derselben Seite. |
| `Could not resolve hostname` | Der Name des Hubs ist falsch, oder du hast kein Internet. `blackup backup remote show` zeigt den Namen. |
| `Connection timed out`, `Connection refused` | Der Hub ist aus, oder sein SSH ist von dort, wo du bist, nicht erreichbar. |
| `the hub is busy …` | Versuch es in einer Minute wieder. |

Hat sich der Schlüssel des Hubs wirklich geändert, zum Beispiel weil er neu aufgesetzt wurde, warnt SSH dich deutlich. Vergewissere dich, dass das der Grund ist, bevor du den alten mit `ssh-keygen -R hub.example.org` entfernst.

Bis der Hub antwortet, geht noch das: [Ohne den Hub](without-the-hub.de.md).

## "Diese Liste ist nicht vollständig" bleibt stehen

In blackups eigener Liste der Backups fehlt etwas. Die Backups selbst sind nicht betroffen. Auf dem Gerät, das die Backups macht, meist dem Hub:

```bash
blackup backup reindex Documents
```

Sagt der Hinweis "Einige Einträge fehlen in dieser Liste, weil ihr Pfad zu lang ist. Im Backup sind sie.", hilft das nicht. Diese Dateien holt nur borg heraus: [Notfall: an die Dateien ohne blackup](emergency.de.md).

## Es gibt keinen Hinweis, aber die Version ist nicht da

- **Sie ist älter als die Backups.** Diese reichen bis zu dem Tag zurück, an dem du sie eingeschaltet hast, und werden mit der Zeit weniger.
- **Sie wurde zu schnell überschrieben.** Zwischen zwei Backups zählt nur der letzte Stand.
- **Du hast die Datei auf diesem Gerät geändert oder gelöscht.** Was du selbst änderst oder löschst, bewahrt dieses Gerät nicht auf. Schau bei den Einträgen "auf dem Hub" und "im Backup", oder auf einem anderen Gerät.
- **Die Datei wurde umbenannt.** Ihre früheren Versionen stehen unter dem alten Namen. Such danach.
- **Die Datei wird nicht synchronisiert.** Siehe [Dateien, die nicht synchronisiert werden](ignored-files.de.md).

Mehr dazu: [Woher die Versionen kommen](where-versions-come-from.de.md).
