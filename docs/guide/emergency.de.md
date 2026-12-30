# Notfall: an die Dateien ohne blackup

*English: [emergency.md](emergency.md)*

Das brauchst du, wenn der Hub weg ist und du deine Dateien aus dem Backup holen musst, auf irgendeinem Linux-Computer und ohne blackup.

**Prüfe zuerst, ob du es brauchst.** Jedes andere Gerät im Pool hat auch alle Dateien. Diese Seite ist für den Fall, dass auch sie weg sind, oder dass du einen älteren Stand brauchst.

Probiere es einmal aus, solange alles funktioniert. Es dauert ein paar Minuten, und danach weisst du, dass deine Schlüssel stimmen.

## Was du brauchst

- die **Passphrase** aus deinem Passwortmanager
- den Namen des Unterkontos der Storage Box, etwa `u000000-sub1`
- das Passwort des Hauptkontos der Storage Box
- einen Linux-Computer (64 Bit, Intel oder AMD) mit genug Platz

Ohne die Passphrase kann niemand das Backup lesen.

## Zum Backup kommen

1. Lade borg herunter, das Programm, das das Backup geschrieben hat. Nimm Version 1.4.5: Andere, etwa die aus deinem Linux, passen vielleicht nicht.

   ```bash
   curl -fLo borg https://github.com/borgbackup/borg/releases/download/1.4.5/borg-linux-glibc231-x86_64
   sha256sum borg
   chmod +x borg
   ```

   Die Prüfsumme muss `c8457f70660064d0f45b38283ab4cc65b342970012013201d3aec713a75898fb` sein.

2. Mach einen Schlüssel für die Storage Box, ohne Passwort darauf:

   ```bash
   ssh-keygen -t ed25519 -f ~/.ssh/rescue -N ''
   ```

3. Trage diesen Schlüssel beim Unterkonto ein. `backups` ist dessen Basisverzeichnis; setz deines ein. `sftp` fragt nach dem Passwort des Hauptkontos. Die Schlüssel, die schon in der Datei stehen, bleiben:

   ```bash
   sftp -P 23 u000000@u000000.your-storagebox.de
   get backups/.ssh/authorized_keys
   exit
   (echo; cat ~/.ssh/rescue.pub) >> authorized_keys
   sftp -P 23 u000000@u000000.your-storagebox.de
   put authorized_keys backups/.ssh/authorized_keys
   chmod 600 backups/.ssh/authorized_keys
   exit
   ```

4. Schau, welche Pools es gibt. Jeder Ordner ist ein Pool; er heisst nach der ID des Pools, nicht nach dem Namen, den du kennst:

   ```bash
   ssh -p 23 -i ~/.ssh/rescue u000000-sub1@u000000-sub1.your-storagebox.de ls blackup
   ```

5. Sag borg, wo es suchen soll. Ersetze `<pool-id>` durch einen der Ordnernamen:

   ```bash
   export BORG_RSH='ssh -i ~/.ssh/rescue'
   export BORG_REMOTE_PATH=borg-1.4
   export BORG_REPO='ssh://u000000-sub1@u000000-sub1.your-storagebox.de:23/./blackup/<pool-id>'
   read -rs BORG_PASSPHRASE && export BORG_PASSPHRASE     # Passphrase einfügen, Enter; es wird nichts angezeigt
   ./borg list
   ```

   Du siehst eine Zeile pro Backup. Jede beginnt mit dem Namen des Pools, dann kommt das Datum. Ist es der falsche Pool, nimm den nächsten Ordner.

## Die Dateien herausholen

borg schreibt in den Ordner, in dem du gerade bist. Leg also zuerst einen neuen an:

```bash
mkdir rescued && cd rescued
../borg list ::Documents-2026-12-20T09:41:00Z                       # was ist darin?
../borg extract ::Documents-2026-12-20T09:41:00Z "Trip to Norway"   # nur dieser Ordner
../borg extract ::Documents-2026-12-20T09:41:00Z                    # oder alles
```

`borg extract` verändert am Backup nichts.

Sind die Dateien in Sicherheit, lösche den Schlüssel `rescue` wieder aus `authorized_keys` auf der Storage Box.

## Wenn der Hub noch läuft

Dann geht es kürzer, denn der Hub hat borg und die Schlüssel:

```bash
ssh blackup@hub.example.org
eval "$(blackup backup env Documents)"
borg list
mkdir ~/rescued && cd ~/rescued && borg extract ::Documents-2026-12-20T09:41:00Z
```

## Was schiefgehen kann

- **"Passphrase supplied in … is incorrect."** Füge sie noch einmal ein, ohne Leerzeichen davor oder danach. Jeder Hub hat seine eigene Passphrase.
- **borg kann den Schlüssel im Backup nicht lesen.** Nur dann brauchst du den Papierschlüssel: `./borg key import --paper "$BORG_REPO"`, dann Zeile für Zeile abtippen.
- **Ein neuer Hub soll die alten Backups weiterführen.** Dafür hat blackup keinen Befehl. Richte den neuen Hub mit einem leeren Basisverzeichnis ein, und behalte die alten Backups, bis du sie nicht mehr brauchst.
- **"Failed to create/acquire the lock"** Etwas anderes benutzt das Backup gerade, zum Beispiel der Hub. Warte, bis es fertig ist.

Mehr über borg auf dem Hub: [Backup, vollständig](../backup.de.md#7-notfälle-borg-direkt-benutzen).
