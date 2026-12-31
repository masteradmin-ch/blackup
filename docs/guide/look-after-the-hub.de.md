# Den Hub pflegen

*English: [look-after-the-hub.md](look-after-the-hub.md)*

Das brauchst du ab und zu: um den Hub zu aktualisieren, zu prüfen, zu pausieren oder abzubauen.

Alles davon geschieht auf der Kommandozeile. "Auf deinem Computer" heisst: im Ordner mit den Skripten von blackup, siehe [Einen Hub einrichten](set-up-a-hub.de.md). "Auf dem Hub" heisst: nach `ssh blackup@hub.example.org`.

## Prüfen

Auf dem Hub:

```bash
blackup status                 # läuft alles, gibt es Alarme?
blackup backup status          # wann war das letzte Backup jedes Pools?
df -h                          # wie viel Platz ist noch frei?
```

Das meiste davon zeigt auch das Fenster: den Hub in der Übersicht, seine Backups unter "Hub und Backup", seine Alarme unter "Meldungen". Noch besser: [Lass es dir melden](alerts.de.md).

Hol ein- oder zweimal im Jahr zur Probe eine Datei aus dem Backup zurück. Ein Backup, das noch nie jemand gelesen hat, ist nur eine Hoffnung.

## Aktualisieren

Zuerst der Hub, dann deine anderen Geräte. Der Hub aktualisiert sich nicht selbst, und `blackup update` weigert sich dort. Auf deinem Computer:

```bash
git fetch --tags
git checkout v0.8.1            # die gewünschte Version
scripts/hub/setup.sh blackup@hub.example.org --name home-server
```

Seit Version 0.8.1 behält der Hub seinen Namen, wenn du `--name` weglässt. Mit einer älteren Version **gib immer denselben `--name` an wie beim ersten Mal**: Sonst heisst der Hub wieder `hub`. Dateien und Einstellungen bleiben, wie sie sind.

Danach kommen die anderen Geräte, siehe [Updates](updates.de.md). Um das Betriebssystem des Hubs kümmerst du dich selbst.

## Pausieren

Auf dem Hub:

```bash
blackup pause --for 1h
blackup resume
```

Solange er pausiert, gibt der Hub nichts weiter und macht keine Backups. Frühere Versionen zurückholen geht trotzdem. Die anderen Geräte zeigen ihn als offline.

## Einen Pool vom Hub nehmen

Auf einem anderen Gerät im Pool:

```bash
blackup pool remove Documents home-server
```

Der Hub bekommt von diesem Pool nichts mehr. Was er schon hat, bleibt dort, bis du es löschst, und auch die Backups bleiben. Der Einladungscode wird erneuert, alte Codes gelten nicht mehr.

## Ein Gerät aussperren

Ist ein Gerät verloren oder gestohlen, entferne es aus jedem Pool: `blackup pool remove Documents laptop`. Damit verliert es auch den Zugang zu den Versionen dieses Pools auf dem Hub. Die Dateien, die schon auf dem Gerät liegen, lassen sich nicht aus der Ferne löschen.

Willst du nur den Zugang zum Hub wegnehmen, auf deinem Computer:

```bash
scripts/hub/allow-restore.sh blackup@hub.example.org --client you@laptop --remove
```

Ist der Laptop nicht mehr erreichbar, lösche auf dem Hub seine Zeile in der Datei `~/.ssh/authorized_keys`. Es ist die Zeile, in der `--device` und die ID des Laptops stehen. Wie die ID beginnt, zeigt `blackup pool show Documents`, solange der Laptop noch im Pool ist. Lass die Zeilen ohne `--device` stehen: Mit ihnen meldest du dich selbst auf dem Hub an.

## Den Hub abbauen

1. Nimm alle Pools vom Hub, wie oben.
2. Auf deinem Computer:

   ```bash
   scripts/hub/remove.sh blackup@hub.example.org                                 # blackup selbst
   scripts/hub/create-service-user.sh admin@hub.example.org --remove             # sein Konto
   ```

So bleiben die Dateien auf dem Hub liegen. Mit `--purge` werden sie auch gelöscht: Das erste Skript zeigt dann eine Liste und will, dass du `yes` tippst. Das zweite fragt nicht: Mit `--purge` löscht es alles im persönlichen Ordner des Kontos.

**Bevor du `--purge` benutzt:** Es löscht auch die Passphrase und die Schlüssel, die auf dem Hub liegen. Ohne die Passphrase kann niemand mehr die Backups lesen. Prüfe also zuerst, ob die Passphrase und der Papierschlüssel jedes Pools in deinem Passwortmanager stehen, siehe [Backups einschalten](turn-on-backups.de.md). Prüfe auch, ob ein anderes Gerät alle Dateien hat.

Die Backups in der Storage Box rühren die Skripte nie an; lösche sie dort selbst, wenn du sie nicht mehr willst.

Wenn du unsicher bist, schau zuerst mit `--dry-run`.

## Was schiefgehen kann

- **Der Hub heisst plötzlich `hub`.** Ein Update mit einer Version vor 0.8.1 lief ohne `--name`. Führe `setup.sh` noch einmal mit dem richtigen Namen aus.
- **Der Hub zeigt nach dem Update eine alte Version.** Die Skripte installieren, was im Ordner ausgecheckt ist. Schau mit `git describe` nach und checke die gewünschte Version aus.
- **Der Hub kommt nicht zurück.** Auf dem Hub: `systemctl --user status blackup` und `journalctl --user -u blackup`. Siehe [blackup startet nicht](does-not-start.de.md).
- **Die Platte ist voll.** Der Hub hört auf zu synchronisieren, gelöscht wird nichts. Schaff Platz oder nimm einen Pool vom Hub.

Alle Einzelheiten: [Der Hub, vollständig](../hub.de.md).
