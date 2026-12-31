# Einen Hub einrichten

*English: [set-up-a-hub.md](set-up-a-hub.md)*

Das brauchst du einmal, wenn du dich für einen Hub entschieden hast. Am Schluss ist ein Pool darauf. Lies zuerst [Brauche ich einen Hub?](need-a-hub.de.md): Der Hub kann in seinen Pools alles lesen.

Das geht nur auf der Kommandozeile. Im Fenster gibt es dafür keinen Knopf.

## Bevor du anfängst

Auf **deinem Computer** brauchst du:

- blackup mit mindestens einem Pool, siehe [Dein erster Pool](first-pool.de.md)
- `git`, `make`, `curl` und Go 1.26 oder neuer (die Programmiersprache, in der blackup geschrieben ist)
- einen SSH-Schlüssel vom Typ ed25519 oder RSA. SSH ist der verschlüsselte Weg, sich auf einem anderen Computer anzumelden. `ls ~/.ssh/*.pub` zeigt die Schlüssel, die du hast; `ssh-keygen -t ed25519` macht einen.

Auf **dem Hub** brauchst du Linux (64 Bit, Intel oder AMD) mit systemd und Python 3, und ein Konto, das `sudo` ohne Passwort darf. In den Beispielen heisst es `admin@hub.example.org`. Setz dein eigenes ein.

Melde dich einmal von Hand an, damit dein Computer den Hub kennt:

```bash
ssh admin@hub.example.org
```

## Einrichten

Alle Befehle laufen auf deinem Computer.

1. Hol die Skripte von blackup, in der Version, die du verwendest:

   ```bash
   git clone https://github.com/masteradmin-ch/blackup
   cd blackup
   git checkout v0.8.0
   ```

2. Leg auf dem Hub ein Konto für blackup an. Es heisst `blackup`, hat kein Passwort und keine besonderen Rechte:

   ```bash
   scripts/hub/create-service-user.sh admin@hub.example.org
   ```

3. Installiere blackup auf dem Hub und gib dem Gerät einen Namen:

   ```bash
   scripts/hub/setup.sh blackup@hub.example.org --name home-server
   ```

   Am Schluss siehst du die Version, die Adressen des Hubs und ob er erreichbar ist. Schreib dir diesen Befehl auf: Du brauchst ihn für jedes Update wieder. Seit Version 0.8.1 behält der Hub seinen Namen, wenn du `--name` dann weglässt.

4. Hat dein Anbieter eine eigene Firewall, öffne dort Port 22000, für TCP und UDP. Die Skripte können das nicht.

5. Bring einen Pool auf den Hub. Das macht einen Einladungscode und reicht ihn weiter, ohne ihn anzuzeigen:

   ```bash
   blackup pool invite Documents | scripts/hub/join.sh blackup@hub.example.org
   ```

   Wiederhole diese Zeile für jeden Pool, der auf den Hub soll. Der Pool muss für neue Geräte offen sein.

## Prüfen, ob es klappt

```bash
blackup pool show Documents
```

`home-server` erscheint in der Liste der Geräte. Die Spalte `SYNC` zeigt, wann er alles hat. Im Fenster siehst du dasselbe in der Übersicht: Der Hub ist "Aktuell", sobald alle Dateien angekommen sind. Bei einem grossen Pool kann das Stunden dauern.

Auf dem Hub liegen die Dateien in `/home/blackup/blackup/Documents`.

## Was schiefgehen kann

- **`create-service-user.sh` bricht wegen `sudo` ab.** Das Admin-Konto muss `sudo` ohne Passwort dürfen. Danach kannst du ihm dieses Recht wieder nehmen.
- **"Permission denied (publickey)"** Der Hub nimmt deinen Schlüssel nicht an. Führe Schritt 2 noch einmal aus und nenne den Schlüssel: `--key ~/.ssh/id_ed25519.pub`. Es muss die Datei sein, die auf `.pub` endet.
- **Eine Warnung sagt, dass der Port nicht erreichbar ist.** Meist ist es die Firewall des Anbieters, siehe Schritt 4. Der Hub funktioniert trotzdem, aber langsamer, über Vermittlungsserver.
- **Der Hub erscheint nicht im Pool.** Öffne den Pool für neue Geräte und führe Schritt 5 noch einmal aus. Siehe [Der Beitritt wird nicht fertig](joining-does-not-finish.de.md).
- **Du willst zuerst sehen, was passieren würde.** Alle Skripte in `scripts/hub` kennen `--dry-run`: Dann zeigen sie nur, was sie tun würden.

Weiter: [Backups einschalten](turn-on-backups.de.md). Alle Optionen stehen unter [Der Hub, vollständig](../hub.de.md).
