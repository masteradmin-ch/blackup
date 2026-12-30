# Ein Gerät mit dem Hub verbinden

*English: [connect-to-hub.md](connect-to-hub.md)*

Das brauchst du einmal pro Gerät, damit es die Backups des Hubs zeigen und Dateien daraus zurückholen kann.

Mit dem Hub im selben Pool zu sein genügt nicht. Synchronisieren geht damit schon. Nach früheren Versionen fragt das Gerät den Hub aber über eine zweite, eigene Verbindung, mit einem Schlüssel, der sonst nichts darf.

[Film: Dieses Gerät mit dem Hub verbinden](https://blackup.app/films/de/hub-connect.mp4)

Der Film öffnet "Hub und Backup", tippt unter "Zugang zum Hub" die Adresse des Hubs ein und klickt auf "Einrichten". Das Fenster zeigt eine Textzeile, die kopiert und auf dem Hub eingetragen wird. Kurz darauf steht der Pool auf "Gesichert".

## Im Fenster

Das Gerät muss den Hub über SSH erreichen können.

1. Öffne auf dem Gerät ein Terminal und verbinde dich einmal von Hand mit dem Hub. Das erzeugt den Schlüssel, und das Gerät lernt den Hub kennen:

   ```bash
   blackup backup remote set blackup@hub.example.org
   ssh -i ~/.ssh/blackup_restore -o IdentitiesOnly=yes -T blackup@hub.example.org
   ```

   Der zweite Befehl fragt, ob du dem Hub vertraust. Vergleiche den Fingerabdruck mit dem deines Hubs und tippe dann `yes`. Der Hub selbst zeigt ihn mit `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. Danach kommt ein Fehler, etwa "Permission denied". Das ist an dieser Stelle normal.

2. Öffne im Fenster "Hub und Backup". Unter "Zugang zum Hub" ist die Adresse schon eingetragen. Hast du den ersten Befehl oben ausgelassen, tippe sie bei "SSH-Ziel des Hubs (Host, Benutzer@Host oder SSH-Alias)" ein und klicke auf "Einrichten".

3. Jetzt muss der Hub den Schlüssel dieses Geräts kennenlernen. Am einfachsten geht das mit einem Skript. Führe es auf dem Computer aus, von dem aus du den Hub eingerichtet hast, im Ordner mit den Skripten von blackup:

   ```bash
   scripts/hub/allow-restore.sh blackup@hub.example.org --client local          # dieser Computer selbst
   scripts/hub/allow-restore.sh blackup@hub.example.org --client you@laptop     # ein anderes Gerät, über SSH
   ```

4. Zurück im Fenster: Steht dort immer noch, dass der Hub nicht erreichbar ist, klicke auf "Nochmals versuchen". Unter "Backups deiner Pools" erscheinen deine Pools.

## Die Zeile von Hand eintragen

Erreicht das Skript das Gerät nicht, nimm im Fenster "Zeile kopieren" und trage die Zeile auf dem Hub am Ende der Datei `/home/blackup/.ssh/authorized_keys` ein. Lass die Zeilen stehen, die schon da sind: Mit ihnen meldest du dich selbst auf dem Hub an.

Vorher musst du an der Zeile etwas ändern. Sie beginnt mit `command="blackup remote-serve`. Der Hub braucht dort den ganzen Pfad:

```
command="env XDG_RUNTIME_DIR=/run/user/<uid> /home/blackup/.local/bin/blackup remote-serve --device …
```

Die Zahl für `<uid>` zeigt `id -u` auf dem Hub, als Benutzer `blackup`. Den Rest der Zeile lässt du, wie er ist.

## Prüfen, ob es klappt

```bash
blackup backup status --via-hub
blackup pool versions Documents .
```

Der erste Befehl zeigt die Backups des Hubs, der zweite die früheren Stände des Pools. Im Fenster bietet der Reiter "Frühere Versionen" jetzt frühere Tage an.

## Was das Gerät darf

Mit diesem Schlüssel kann das Gerät nach Versionen, Dateien, Meldungen und Backup-Einstellungen fragen, und nur für Pools, in denen es Mitglied ist. Auf dem Hub anmelden kann es sich damit nicht.

"Hub-Zugang entfernen" sorgt dafür, dass dieses Gerät den Hub nicht mehr fragt. Wie du ein Gerät auf der Seite des Hubs aussperrst, steht unter [Den Hub pflegen](look-after-the-hub.de.md).

## Was schiefgehen kann

- **"Der Hub ist nicht erreichbar" bleibt stehen.** Den Grund zeigt `blackup backup status --via-hub`. "Host key verification failed" heisst, dass Schritt 1 fehlt. "Permission denied" heisst, dass der Hub den Schlüssel noch nicht kennt: Schritt 3.
- **"Der Hub führt für dieses Gerät keine Pools auf."** Gerät und Hub haben keinen gemeinsamen Pool. Bring einen auf den Hub: [Einen Hub einrichten](set-up-a-hub.de.md), Schritt 5.
- **"Backup aus"** Der Hub hat den Pool, macht aber keine Backups davon. Siehe [Backups einschalten](turn-on-backups.de.md).
- **"Der Hub ist zu alt für diese Funktion."** Aktualisiere den Hub, siehe [Den Hub pflegen](look-after-the-hub.de.md).
- **Zuhause geht es, unterwegs nicht.** Der Hub muss über SSH auch von dort erreichbar sein, wo du bist.
