# Auf der Kommandozeile

*English: [versions-command-line.md](versions-command-line.md)*

Das brauchst du, wenn du ohne Fenster arbeitest, zum Beispiel über SSH, oder Dateien in einem Skript zurückholen willst.

Es sind drei Befehle: `browse` schaut sich um, `versions` listet die Versionen eines Pfads auf, `restore` holt etwas zurück. Die Ausgaben von blackup auf der Kommandozeile sind englisch.

## Umschauen

```bash
blackup pool browse Documents                              # wie er jetzt ist, samt Gelöschtem
blackup pool browse Documents "Garden house"               # nur dieser Ordner
blackup pool browse Documents --search budget              # Namen im ganzen Pool suchen
blackup pool browse Documents --at "2026-12-20 18:00"      # wie er damals war
```

Die Antwort sieht so aus:

```
Now
NAME             CHANGED           SIZE    NOTE
Invoices/        2026-12-20 10:57  1 file
Trip to Norway/  -                 1 file  Deleted before 2026-12-20 10:58
budget-2026.ods  2026-12-20 10:41  10 B
```

## Die Versionen einer Datei oder eines Ordners auflisten

```bash
blackup pool versions Documents budget-2026.ods
```

Jede Zeile beginnt mit einer ID. Sie sagt, wo die Version liegt: `local:` auf diesem Gerät, `hub:` auf dem Hub, `backup:` im Backup. `current` ist die Datei, wie sie jetzt ist.

## Etwas zurückholen

Sag **was**, **von wann** und **wohin**.

| Von wann | |
|---|---|
| `--version <id>` | genau diese Version, mit einer ID aus `pool versions` |
| `--at <zeit>` | die neueste Version bis zu diesem Zeitpunkt |

| Wohin | |
|---|---|
| nichts | ein neuer Ordner unter `~/blackup-restore/`; der Pool bleibt, wie er ist |
| `--to <ordner>` | dieser Ordner; er muss leer oder neu sein und ausserhalb aller Pools liegen |
| `--beside` | neben das Original, mit dem Datum im Namen |
| `--in-place` | an den alten Ort, auf allen Geräten; was ersetzt wird, bleibt auf diesem Gerät als frühere Version |

Einen Zeitpunkt schreibst du so: `"2026-12-20 18:00"`, `2026-12-20` (der Beginn dieses Tages), `"today 14:00"`, `"yesterday 18:00"`, oder `15m`, `2h`, `3d` für "so lange her".

```bash
blackup pool restore Documents budget-2026.ods --at 2d
blackup pool restore Documents "Trip to Norway" --at "2026-12-20 18:00" --in-place --dry-run
blackup pool restore Documents "Trip to Norway" --at "2026-12-20 18:00" --in-place
blackup pool restore Documents . --at "2026-12-20 18:00" --to ~/documents-dezember
```

- **`--in-place` fragt nicht nach.** Nimm zuerst `--dry-run` dazu: Das zeigt, was passieren würde, und schreibt nichts.
- `--in-place` löscht nichts. Dateien, die es damals noch nicht gab, bleiben.
- Der Punkt steht für den ganzen Pool.
- `--beside` fragt ab 1 GB nach, weil die Kopie auf alle Geräte geht. `--yes` beantwortet die Frage.

## Was schiefgehen kann

- **"there is no state at or before …"** Das älteste Backup ist jünger als dein Zeitpunkt. Die Meldung nennt das älteste.
- **"restore target must be outside the pool; use --in-place to write into the pool"** Wähle für `--to` einen anderen Ordner, oder nimm `--beside`.
- **"the hub is not reachable, so hub/backup versions are unknown"** `--at` braucht den Hub. Nimm eine Version mit `local:` oder versuch es später. Siehe [Ohne den Hub](without-the-hub.de.md).
- **Ein Name mit Leerzeichen wird nicht gefunden.** Setz ihn in Anführungszeichen.
- **Es erscheint eine Zeile über den Hub oder eine unvollständige Liste.** Siehe [Frühere Versionen fehlen](versions-missing.de.md).

Alle Einzelheiten, zum Beispiel was ausgelassen wird und wie Namen entstehen: [Backup, vollständig](../backup.de.md#6-versionen-und-wiederherstellen).
