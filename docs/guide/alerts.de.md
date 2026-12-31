# Lass dir melden, wenn etwas nicht stimmt

*English: [alerts.md](alerts.md)*

Das brauchst du, damit du nicht selbst nachschauen musst: blackup schreibt dir, wenn Backups fehlschlagen, eine Platte voll ist oder die Synchronisation zu lange pausiert.

Es gibt drei Wege, und du kannst mehrere zugleich nutzen:

| Weg | Was du brauchst |
|---|---|
| Handy | die kostenlose App ntfy; ein Konto ist nicht nötig |
| E-Mail | ein Postfach, das Mails verschicken darf, mit Servername und Passwort |
| Uptime Kuma | ein eigenes Uptime Kuma, ein Programm, das Server überwacht; es merkt auch, wenn der Hub tot ist |

## Zuerst auf dem Hub einrichten

Jedes Gerät meldet nur, was es selbst sieht. Die Backups macht der Hub, also muss **der Hub** dir schreiben können. Das geht nur auf der Kommandozeile, auf dem Hub. Im Fenster richtest du die Meldungen des Geräts ein, an dem du sitzt, nicht die des Hubs.

```bash
ssh blackup@hub.example.org
```

**Handy**

```bash
blackup notify set ntfy --generate-topic
blackup notify enable ntfy
blackup notify test ntfy
```

Der erste Befehl zeigt ein Topic, einen langen geheimen Namen. Abonniere es in der ntfy-App auf dem Server `https://ntfy.sh`. Behandle es wie ein Passwort: Wer es kennt, liest mit. Ans Handy gehen nur Titel und Zeit, keine Dateinamen. In den Titeln stehen aber Namen von Pools und Geräten.

**E-Mail**

```bash
mkdir -m 700 -p ~/.blackup-secrets
( umask 077; cat > ~/.blackup-secrets/smtp-password )   # Passwort einfügen, Enter, Ctrl-D
blackup notify set mail --host smtp.example.org --user blackup@example.org \
  --password-file ~/.blackup-secrets/smtp-password \
  --from blackup@example.org --to you@example.org
blackup notify enable mail
blackup notify test mail
```

**Uptime Kuma**

Leg in Kuma einen Monitor vom Typ "Push" an und setz sein Intervall auf 30 Minuten. Kopiere seine Push-URL.

```bash
( umask 077; cat > ~/.blackup-secrets/kuma-push-url )   # URL einfügen, Enter, Ctrl-D
blackup notify set kuma --push-url-file ~/.blackup-secrets/kuma-push-url
blackup notify enable kuma
```

`blackup notify test` antwortet mit `ok` für jeden Weg, der funktioniert.

## Dasselbe für dein eigenes Gerät, im Fenster

[Film: Meldungen aufs Handy bekommen](https://blackup.app/films/de/messages-phone.mp4)

Der Film öffnet "Meldungen" und "Wohin Meldungen gehen" und klickt bei "Handy (ntfy)" auf "Ändern". "Topic erzeugen" macht den geheimen Namen. Dann wird "Ans Handy senden" eingeschaltet, und "Test senden" antwortet mit "Handy (ntfy): gesendet".

1. Öffne "Meldungen" und wähle "Wohin Meldungen gehen".
2. Klicke bei "Handy (ntfy)", "E-Mail" oder "Monitor (Uptime Kuma)" auf "Ändern".
3. Fürs Handy klicke auf "Topic erzeugen" und abonniere das Topic in der App. Bei den anderen füllst du die Felder aus und klickst auf "Speichern". Passwörter werden hier nicht eingetippt: Leg jedes in eine Datei, die nur du lesen kannst, und gib den Pfad der Datei an.
4. Leg den Schalter um. Er wirkt sofort.
5. Klicke auf "Test senden" und prüfe, ob die Meldung ankommt.

Das lohnt sich für ein Gerät ohne Hub, oder um von einer vollen Platte auf diesem Gerät zu erfahren.

## Was blackup meldet

- Ein Backup schlägt seit mehr als 6 Stunden fehl oder hat eine falsche Einstellung
- Ein Pool ist plötzlich leer oder viel kleiner
- Auf einer Platte sind weniger als 10 % frei
- Die Synchronisation pausiert seit über 24 Stunden oder ist nach einer Pause nicht wieder angelaufen
- Ein Hinweis: Ignorierte Dateien wurden [beiseitegelegt](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst), weil ihr Ordner auf einem anderen Gerät gelöscht oder umbenannt wurde
- Wenn du willst: Ein Gerät wurde lange nicht gesehen. Das schaltest du pro Gerät ein: `blackup notify stale laptop 3d`

Jeder Alarm wird einmal gesendet, und "Resolved: …", wenn er vorbei ist. Die Texte sind englisch. Die Grenzen stehen unter "Wann etwas gemeldet wird", auf der Kommandozeile `blackup notify set --alarm-after 6h --disk-min-free 10% --remind 1d`.

## Wenn du eine Meldung gesehen hast

[Film: Eine Meldung quittieren](https://blackup.app/films/de/messages-ack.mp4)

Der Film zeigt eine Meldung unter "Jetzt" und klickt auf "Quittieren". Sie bekommt den Vermerk "quittiert" und zählt nicht mehr als etwas, das dich braucht.

Die Meldung bleibt, bis ihre Ursache weg ist, dann wandert sie zu "Früher". Auf einem Gerät, das [mit dem Hub verbunden](connect-to-hub.de.md) ist, siehst du auch die Meldungen des Hubs und kannst sie quittieren.

Auf der Kommandozeile: `blackup notify status` zeigt offene Alarme mit ihrer ID, `blackup notify ack <id>` quittiert einen.

## Was schiefgehen kann

- **"No channel is enabled."** Der Weg ist eingerichtet, aber nicht eingeschaltet: `blackup notify enable ntfy`
- **"… is readable by others; run chmod 600 …"** Andere auf diesem Computer könnten die Datei mit dem Passwort lesen. Führe den Befehl aus, den die Meldung nennt.
- **Der Test sagt `FAILED`.** Der Grund steht daneben. Bei E-Mail ist es meist das Passwort, der Servername oder der Port: 587 mit `--tls starttls`, oder 465 mit `--tls tls`.
- **"Die Einstellungen für Meldungen sind nicht lesbar. Es wird nichts gesendet."** Die Datei mit den Einstellungen ist beschädigt. Richte die Wege neu ein.
- **Der Hub ist aus, und es kommt keine Meldung.** Ein ausgeschalteter Hub kann nicht schreiben. Das merkt nur Uptime Kuma.
