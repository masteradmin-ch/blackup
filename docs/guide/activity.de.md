# Was passiert ist, was fehlt

*English: [activity.md](activity.md)*

Das brauchst du, wenn du wissen willst, welches Gerät eine Datei geändert oder gelöscht hat oder warum ein Gerät noch nicht aktuell ist.

## Wer hat eine Datei geändert?

[Film: Wer hat das geändert?](https://blackup.app/films/de/activity-who.mp4)

Im Film wird `Invoices/` bei "Pfad beginnt mit" eingetippt. Nach einem Klick auf "Filtern" stehen nur noch die Änderungen in diesem Ordner da, jede mit Gerät und Zeit.

1. Öffne den Pool und wähle den Reiter "Aktivität". Du siehst "Änderungen", die neuesten zuerst.
2. Zum Suchen tippst du den Anfang des Pfads bei "Pfad beginnt mit" ein, zum Beispiel `Invoices/`. Gross- und Kleinschreibung zählt.
3. Willst du nur ein Gerät sehen, tippe seinen Namen bei "Gerät (Name oder ID)" ein.
4. Klicke auf "Filtern".

Jede Zeile zeigt die Datei, was mit ihr passiert ist ("geändert", "gelöscht", "Konflikt" oder "Konflikt gelöst"), das Gerät und die Zeit. "hier" ist dieses Gerät.

Diese Liste führt jedes Gerät für sich. Sie beginnt mit seinem Beitritt zum Pool, und Einträge bleiben 30 Tage. Die Liste sagt dir, was passiert ist, bewahrt aber keine Inhalte auf. Dafür gibt es [Eine gelöschte Datei finden](deleted-file.de.md).

## Was fehlt noch?

[Film: Was fehlt noch?](https://blackup.app/films/de/activity-waiting.mp4)

Im Film wird der Pool Photos noch übertragen. Unter "Ausstehend" wird das Gerät `desktop` gewählt. Die Liste zeigt, welche Fotos es noch nicht hat und wie viel noch fehlt.

1. Öffne den Pool, wähle den Reiter "Aktivität" und dann "Ausstehend".
2. Wähle bei "Für Gerät" das Gerät, um das es geht.

Oben steht, wie viele Dateien fehlen und wie gross sie zusammen sind. Ist das Gerät aus, wartet die Liste mit ihm: Die Dateien gehen hinüber, sobald beide an sind.

## Statistik und Pool-Ereignisse

- **"Statistik"** zeigt, wie viele Dateien sich an jedem der letzten 7 Tage geändert haben, hier und auf anderen Geräten.
- **"Pool-Ereignisse"** zeigt, wer den Pool angelegt hat, beigetreten ist, ihn verlassen hat oder entfernt wurde und wann Einstellungen geändert wurden. Das hilft, wenn ein Gerät aus dem Pool verschwunden ist.

## Auf der Kommandozeile

```bash
blackup pool history Documents --path Invoices/     # wer was geändert hat
blackup pool history Documents --device desktop --since 7d
blackup pool pending Documents                      # was diesem Gerät fehlt
blackup pool pending Documents --device desktop     # was dem anderen fehlt
blackup pool stats Documents
blackup pool events Documents
```

`history` und `events` zeigen die neuesten 50 Einträge, `pending` zeigt 100 Dateien. Mit `--limit 200` siehst du mehr. Alles zeigt `--limit 0` bei `history` und `events` und `--all` bei `pending`.

## Was schiefgehen kann

- **"Keine Änderungen aufgezeichnet."** Der Pfad im Filter beginnt beim Ordner des Pools, also `Invoices/` und nicht `/home/you/Documents/Invoices/`.
- **Die Zahl unter "Ausstehend" wird nicht kleiner.** Eines der beiden Geräte ist aus, pausiert oder nicht erreichbar: [Geräte finden sich nicht](devices-do-not-connect.de.md).
- **In einer Zeile steht "Lücke".** Dieses Gerät konnte eine Weile nichts aufzeichnen. Änderungen aus dieser Zeit fehlen in der Liste. Die Dateien selbst sind nicht betroffen.
- **Eine fehlende Datei steht nicht in der Liste.** Vielleicht gehört sie zu den [Dateien, die nicht synchronisiert werden](ignored-files.de.md).
