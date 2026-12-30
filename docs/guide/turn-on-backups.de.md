# Backups einschalten

*English: [turn-on-backups.md](turn-on-backups.md)*

Das brauchst du einmal pro Hub, und einen Schritt davon wieder für jeden neuen Pool. Am Schluss gibt es ein erstes Backup, und beide Schlüssel liegen in deinem Passwortmanager.

Der Hub macht die Backups mit einem Programm namens borg. Sie werden verschlüsselt, bevor sie den Hub verlassen. Als Ort dafür ist blackup nur mit einer **Hetzner Storage Box** getestet.

## Die Schlüssel: Lies das zuerst

Du wirst zwei Geheimnisse sehen, jedes nur einmal:

| | Wie viele | Wofür |
|---|---|---|
| Passphrase | eine pro Hub | Du brauchst sie, um ein Backup ohne den Hub zu lesen. |
| Papierschlüssel (paper key) | einer pro Pool | Du brauchst ihn zusammen mit der Passphrase, wenn der Schlüssel beim Backup beschädigt ist. |

Der Hub kennt beide. Ist er aber weg, **ist das Backup ohne diese Schlüssel wertlos**. Niemand kann sie dir wiederbeschaffen. Öffne deinen Passwortmanager, bevor du anfängst.

## Bevor du anfängst

- Du hast einen [Hub](set-up-a-hub.de.md) mit mindestens einem Pool.
- Du hast eine Hetzner Storage Box und kennst das Passwort des Hauptkontos.
- In der Konsole von Hetzner hast du ein Unterkonto mit SSH-Zugang und externer Erreichbarkeit angelegt, samt einem Basisverzeichnis. Das Unterkonto heisst etwa `u000000-sub1`. In den Beispielen heisst das Basisverzeichnis `backups`.

## Einrichten

1. Auf deinem Computer, im Ordner mit den Skripten von blackup, in einem normalen Terminalfenster:

   ```bash
   scripts/hub/backup-setup.sh blackup@hub.example.org --storagebox u000000-sub1 --subdir backups
   ```

2. Das Skript zeigt Fingerabdrücke, eine Art Ausweis der Storage Box, und fragt "Do these match the fingerprints Hetzner publishes? [y/N]". Vergleiche sie mit denen in Hetzners Dokumentation zu Storage Boxes. Tippe `y` nur, wenn sie übereinstimmen.
3. Gib das Passwort des Hauptkontos ein, wenn danach gefragt wird. Es wird einmal gebraucht und nicht gespeichert.
4. Das Skript zeigt die **Passphrase**. Kopiere sie jetzt in deinen Passwortmanager. Sie wird nicht noch einmal gezeigt.
5. Melde dich auf dem Hub an und schalte das Backup für einen Pool ein:

   ```bash
   ssh blackup@hub.example.org
   blackup backup enable Documents
   ```

6. Der Befehl zeigt den **Papierschlüssel** dieses Pools. Kopiere auch ihn in deinen Passwortmanager.

Wiederhole die Schritte 5 und 6 für jeden Pool. Ein neuer Pool hat kein Backup, bis du das tust.

## Prüfen, ob es klappt

Noch auf dem Hub:

```bash
blackup backup run Documents
blackup backup status
```

Der erste Befehl wartet, bis das Backup fertig ist. Beim ersten Mal kann das bei einem grossen Pool Stunden dauern. Danach ist der Zustand `OK`:

```
POOL       STATE  LAST SUCCESS  NEXT       ARCHIVES  SIZE (dedup)
Documents  OK     today 20:58   on change  1         1.3 kB
```

Von jetzt an sichert der Hub von selbst. Mach bald noch zwei Dinge: [Lass dir melden, wenn etwas nicht stimmt](alerts.de.md), und probiere den [Notfall](emergency.de.md) einmal aus, solange nichts brennt.

## Was schiefgehen kann

- **Du hast den Papierschlüssel verpasst.** Auf dem Hub: `eval "$(blackup backup env Documents)" && borg key export --paper`
- **Du hast die Passphrase verpasst.** Solange es den Hub gibt, steht sie dort in der Datei `~/.local/state/blackup/backup/passphrase`.
- **Das Skript bricht ab, weil es das Basisverzeichnis nicht gibt.** Prüfe, wie du `--subdir` geschrieben hast, und leg das Verzeichnis in der Konsole von Hetzner an.
- **`CONFIG ERROR` im Status.** Die Storage Box weist den Hub ab, oder eine Einstellung stimmt nicht. Der Grund steht unter der Tabelle. Wenn er behoben ist, führe `blackup backup run Documents` aus.
- **"login to the main account … failed"** Das Passwort war falsch. Gemeint ist das des Hauptkontos, nicht das des Unterkontos. Starte das Skript noch einmal.

Alle Einzelheiten: [Der Hub, vollständig](../hub.de.md#81-auf-dem-hub-einrichten).
