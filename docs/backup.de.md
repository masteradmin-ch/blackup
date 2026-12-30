# Sicherung, Benachrichtigungen, Versionen

> **Hinweis:** Dies ist die deutsche Übersetzung von [backup.md](backup.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

Diese Seite ist für den Betreiber des Hubs (Abschnitte 1 bis 5 und 7) und für
alle, die Dateien zurückholen wollen (Abschnitt 6). Die Einrichtung des Hubs
und seines Sicherungsziels steht in [`hub.de.md`](hub.de.md) (Abschnitt 8), der
Aufbau des Codes in
[`architecture.de.md`](architecture.de.md#10-sicherung-benachrichtigungen-versionen).

Kurz: Der Hub sichert die Pools, in denen er Mitglied ist, mit **borg 1.4.5**,
verschlüsselt und dedupliziert, auf eine **Hetzner Storage Box** (ein
Repository pro Pool). Geht etwas schief, meldet er es per **ntfy**, **Mail**
und/oder **Uptime Kuma**. Frühere Stände von Dateien und Ordnern siehst du dir
mit `blackup pool browse` und `blackup pool versions` an und holst sie mit
`blackup pool restore` zurück, auf dem Hub und auf jedem Client, der den Hub
fragen darf.

Alle Adressen auf dieser Seite sind Platzhalter (`example.org`,
`u000000-sub0`); echte Zugangsdaten gehören nie ins Repo. `<hub>` ist das
SSH-Ziel des Dienstbenutzers auf dem Hub, `blackup@<host>`, wobei `<host>` die
Hub-Maschine ist (alle Platzhalter: [`hub.de.md`](hub.de.md)).

## 1. Was gesichert wird

- Der **Datenordner** jedes Pools, für den `blackup backup enable <pool>`
  ausgeführt wurde (standardmässig keiner). Ein Archiv heisst
  `<pool-name>-<UTC time>`, z. B. `Projects-2026-10-09T16:02:11Z`; andere
  Zeichen als `A–Z a–z 0–9 . _ -` im Pool-Namen werden zu `_`.
- **Nicht** gesichert: Syncthings eigene Dateien im Wurzelordner des Pools
  (`.stfolder`, `.stversions`, `.stignore`; blackup schreibt `.stignore` aus
  dem Ledger neu) und temporäre Dateien (`.syncthing.*.tmp`, `~syncthing~*.tmp`)
  in allen Ordnern. Eine `.stignore` in einem Unterordner ist eine normale
  Datei und wird gesichert.
- **Nicht** gesichert: Steuerordner und Ledger (sie enthalten das
  Pool-Geheimnis; ein Pool lässt sich mit einer neuen Einladung wieder
  einrichten).
- Was die Ausschlussliste des Pools ausschliesst, erreicht den Hub gar nicht
  erst und ist daher auch nicht in der Sicherung.
- Das Ziel ist `<target>/<pool-id>`, z. B.
  `ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/<pool-id>`.
  Ein Repository ist borgs Speicher für alle Archive eines Pools. Die
  Verschlüsselung ist `repokey-blake2`; der Schlüssel liegt im Repository,
  geschützt durch eine Passphrase (eine pro Hub).

## 2. Auf dem Hub einrichten

*Schritt für Schritt: [Backups einschalten](guide/turn-on-backups.de.md)*

Voraussetzung: Die Hub-Instanz läuft (`scripts/hub/setup.sh`, siehe
[`hub.de.md`](hub.de.md) Abschnitt 2). Dann auf deiner Maschine in einem
Checkout des Repositorys:

```bash
scripts/hub/backup-setup.sh <hub> --storagebox uNNNNNN-subN --subdir <base-directory>
# test instance: blackup-test@<host> … --instance test
# only show: … --dry-run
```

Das Skript lädt borg 1.4.5 herunter (Standalone-Binary, SHA256 im Skript
festgenagelt), legt den Hub-Schlüssel `~/.ssh/blackup_storagebox` an, lässt dich
die Host-Schlüssel der Box bestätigen, fügt den Schlüssel über den Hauptaccount
zu den `authorized_keys` des Sub-Accounts hinzu (und fragt **einmal nach dem
Passwort des Hauptaccounts**) und ruft zuletzt `blackup backup init` auf. Alle
Schritte im Detail: [`hub.de.md`](hub.de.md) Abschnitt 8.1.

**In einem echten Terminal ausführen:** Wegen dieser Abfragen
(Host-Schlüssel-Bestätigung, Passwort des Hauptaccounts) nicht über nicht
interaktive Wrapper (z. B. ein Wrapper-Skript, CI) starten.

**Passphrase:** `backup init` zeigt sie **genau einmal** im Terminal. Sofort in
den Passwortmanager legen. Auf dem Hub liegt sie in
`<state>/backup/passphrase` (0600).

Danach die Pools einzeln auf dem Hub hinzufügen:

```bash
blackup backup enable Projects     # creates the repository, shows the paper key once
blackup backup status
```

**Papierschlüssel** (der Schlüssel des Repositorys als tippbarer Text):
`backup enable` gibt `borg key export --paper` des neuen Repositorys einmal
aus, aber nur, wenn es das Repository anlegt; bei einem bestehenden zeigt es
stattdessen, wie man ihn erneut bekommt
(`eval "$(blackup backup env <pool>)" && borg key export --paper`). Ebenfalls in
den Passwortmanager legen (einer pro Pool). Er wird nur gebraucht, wenn der
Schlüssel im Repository selbst beschädigt ist (Abschnitt 7).

`backup disable <pool>` hört auf zu sichern, das Repository bleibt. blackup
löscht nie ein Repository.

Ein lokales Ziel (`blackup backup init --target /abs/folder`) funktioniert
ebenfalls, z. B. für Tests oder eine USB-Platte; dann ohne `--ssh-key`.

## 3. Wann gesichert wird

*Schritt für Schritt: [Wann Backups laufen und wie lange sie bleiben](guide/backup-schedule.de.md)*

Der Daemon prüft jeden aktivierten Pool jede Minute. Eine Sicherung entsteht,
wenn **alle** Bedingungen erfüllt sind:

1. Seit dem letzten erfolgreichen Lauf hat sich etwas geändert (ein
   Daemon-Neustart oder eine Lücke im Verlauf zählt ebenfalls als Änderung).
2. Die letzte Änderung liegt mindestens die **Ruhezeit** (`quiet`) zurück.
3. Der Pool ist auf dem Hub **vollständig** (Syncthing-Ordner `idle`, nichts
   ausstehend).

Gibt es Änderungen, sichert der Hub spätestens nach `max_interval` seit dem
letzten Erfolg trotzdem; ist der Pool dann nicht vollständig, erscheint
`partial_sync` im Status ("the last archive was taken while the pool was still
syncing"). Ohne Änderungen läuft nichts.

Solange das sichernde Gerät [pausiert](operation.de.md#6-pausieren) ist, beginnt
kein neuer Lauf: ein laufender wird fertig, `backup run` wird abgelehnt, und
`backup status` sagt "syncing is paused". `enable`, `reindex` und
Wiederherstellen gehen weiterhin. Fällige Sicherungen folgen nach dem
Fortsetzen, und `alarm_after` zählt ab dann neu. Bis Syncthing nach der Pause
zurück ist, bleibt `backup run` abgelehnt.

Ein Lauf ist `borg create` (neues Archiv) → `borg prune` (löscht alte Archive
nach den Aufbewahrungsregeln) → höchstens alle 7 Tage `borg compact` (gibt den
Platz gelöschter Archive frei); Fristen 6 h / 1 h / 1 h. Pro Gerät läuft immer
nur ein borg; Wiederherstellungen warten darauf. Fährt der Daemon herunter,
bekommt ein laufendes borg das Signal zum Abbrechen (SIGINT) und darf sauber
anhalten; der unterbrochene Lauf zählt nicht als Fehler.

Einstellungen (ohne Pool: global; mit Pool: eine Abweichung für diesen Pool;
`--reset` verwirft die Abweichungen eines Pools):

| Flag | Standard | Bedeutung |
|---|---|---|
| `--quiet` | `1m` | Ruhezeit nach der letzten Änderung (`0` = sofort) |
| `--max-interval` | `6h` | mindestens so oft sichern, wenn sich etwas geändert hat |
| `--keep-within` | `2d` | alle Archive dieses Zeitraums behalten |
| `--keep-daily` / `--keep-weekly` / `--keep-monthly` | `7` / `4` / `12` | ein Archiv pro Tag/Woche/Monat |
| `--shrink-guard` | `50` | Schwund-Schutz in Prozent (`0` = aus) |

```bash
blackup backup set --keep-daily 14              # global
blackup backup set Projects --quiet 5m          # this pool only
blackup backup set Projects --reset             # back to the global values
```

**Jetzt sichern:** `blackup backup run <pool>` wartet und zeigt das Ergebnis;
`--no-wait` stellt den Lauf nur in die Warteschlange. Ein `run` löscht auch
einen Zustand `CONFIG ERROR` oder `FAILING` (sofort neuer Versuch; der Alarm
bleibt, bis das Ergebnis bekannt ist, sodass es mitten im Lauf kein falsches
"Resolved" gibt). Endet der Lauf mit `FAILING`, `CONFIG ERROR` oder
`SUSPICIOUS`, ist der Exit-Code 1 (nach der Statuszeile), damit Skripte es
bemerken.

**Schutzregeln:**

- **Leer-Schutz:** Ist der Pool-Ordner leer, obwohl das letzte Archiv Dateien
  hatte, sichert der Hub nicht, der Pool wird `SUSPICIOUS`, und es gibt einen
  Alarm. Er prüft stündlich erneut. War das Leeren Absicht:
  `blackup backup run <pool> --accept-shrink`. Fehlt der Ordner ganz, hilft
  `--accept-shrink` nicht; dann stimmt etwas mit dem Ordner nicht.
- **Schwund-Schutz:** Hat ein neues Archiv weniger als `shrink_guard` % der
  Dateien des vorherigen Archivs, bleibt das Archiv, aber `prune` wird
  ausgesetzt (alte Stände bleiben), der Pool ist `SUSPICIOUS`, und es gibt
  einen Alarm. Das bleibt so (auch über weitere Läufe und Fehler hinweg), bis
  du mit `backup run <pool> --accept-shrink` bestätigst.
- **Fehler:** Ein Fehler führt zu `FAILING` mit Wiederholungen (Backoff =
  Wartezeit bis zum nächsten Versuch) nach 5 min, 15 min, 1 h, danach
  stündlich, auch ohne neue Änderung. Erst wenn der Pool länger als
  `alarm_after` (Standard 6 h) `FAILING` ist, gibt es einen Alarm.
- **Konfigurationsfehler** (Repository fehlt, falsche Passphrase, SSH-Schlüssel
  abgelehnt, unbekannter Host-Schlüssel, ungültige Einstellungen) →
  `CONFIG ERROR`, sofort ein Alarm, keine automatische Wiederholung, bis sich
  die Einstellungen ändern oder `backup run` kommt.
- **Lock nach einem Absturz:** Während eines Laufs setzt borg einen Lock im
  Repository. Endete der letzte eigene Lauf nicht sauber (Absturz,
  Stromausfall oder beim Herunterfahren abgebrochen; borg wurde nach 30 s
  möglicherweise hart beendet), bricht blackup den verwaisten Lock vor dem
  nächsten Lauf selbst (`break-lock`), und nur dann.
- **Kaputte Status-Datei:** Ist `<state>/backup/status/<pool-id>.json`
  unlesbar, sichert der Hub diesen Pool nicht mehr, meldet aber sofort den
  Alarm `backup:<pool-id>:status`; `backup status` zeigt den Pool als
  `CONFIG ERROR` mit dem Grund. Die anderen Pools laufen und alarmieren
  normal weiter. Abhilfe: die Datei reparieren oder entfernen (der Pool
  beginnt dann mit einem frischen Status, das Repository bleibt).
- **Pool verlassen:** Ist der Hub kein Mitglied mehr, pausiert die Sicherung
  (`DISABLED`); das Repository bleibt.

## 4. Status und Log

*Schritt für Schritt: [Zustände und Meldungen](guide/states-and-messages.de.md)*

```bash
blackup backup status [<pool>]
```

```
POOL      STATE    LAST SUCCESS  NEXT       ARCHIVES  SIZE (dedup)
Projects  OK       today 14:02   on change  38        1.2 GB
Photos    FAILING  2 days ago    in 12 min  12        80 MB
                   since 2026-10-11 03:10: ssh: connect to host … timed out
```

(Beispiel.) Zustände:

| Zustand | Bedeutung |
|---|---|
| `OK` | der letzte Lauf war erfolgreich (mit einer Warnung: Hinweiszeile `warning: …`) |
| `PENDING` | Änderungen vorhanden, wartet auf Ruhezeit oder Vollständigkeit |
| `RUNNING` | borg läuft gerade |
| `FAILING` | Fehler, der nächste Versuch steht unter `NEXT` |
| `CONFIG ERROR` | Einstellung/Zugang kaputt, wartet auf eine Korrektur oder `backup run` |
| `SUSPICIOUS` | der Leer- oder Schwund-Schutz hat ausgelöst |
| `DISABLED` | abgeschaltet oder der Pool ist kein Mitglied mehr |

Weitere Werkzeuge:

```bash
blackup backup log Projects                 # last runs (start, result, archive, files, new, deleted)
blackup backup log Projects --failed --since 7d
blackup backup reindex Projects             # rebuild the archive index from the repository
journalctl --user -u blackup -f             # service log (every borg run, every delivery)
```

`backup log` liest `<state>/backup/runs/<pool-id>.jsonl` (letzte 2000 Läufe).
Der Archivindex (die Dateiliste pro Archiv, lokal auf dem Hub) ist die Grundlage
des **Katalogs**, einer zusammengeführten Liste pro Pool, aus der `pool browse`
und `pool versions` antworten (siehe
[`architecture.de.md`](architecture.de.md#der-katalog)). `backup reindex` baut
den Index aus dem Repository neu auf; das ist nach dem Verlust des
Zustandsordners nötig oder wenn zu einer Sicherung die Dateiliste fehlt:
`pool versions` meldet dann "not in the local index (run blackup backup
reindex)", und `pool browse` sagt, die Liste sei unvollständig.

Alarme erscheinen auch unter `blackup status` (Abschnitt "Alarms").

Status, `backup log`, Alarme und Benachrichtigungen zeigen einen borg-Fehler
als einzeilige Zusammenfassung (bei einem Absturz von borg selbst die letzte
Zeile seines Python-Tracebacks). Die ganze Ausgabe von borg zum
fehlgeschlagenen Lauf steht im Dienst-Log (`borg_output`).

### 4.1 Backup-Einstellungen des Hubs von einem Client ändern

*Schritt für Schritt: [Wann Backups laufen und wie lange sie bleiben](guide/backup-schedule.de.md)*

Standardmässig kann nur der Hub selbst seine Backup-Einstellungen ändern. Der
Hub-Admin kann den Mitgliedern eines Pools erlauben, die Backup-Einstellungen
dieses Pools innerhalb von Grenzen von ihren eigenen Geräten aus zu ändern. Der
Schalter existiert nur lokal auf dem Hub (dort in einer SSH-Shell) und ist
standardmässig **aus** (`deny`).

Auf dem Hub:

```bash
blackup backup remote-settings allow [--min-keep-within 1d] [--min-keep-daily 7] \
  [--min-keep-weekly 4] [--min-keep-monthly 0] [--min-shrink-guard <pct>] \
  [--max-quiet 1h] [--max-max-interval 1d]
blackup backup remote-settings deny
blackup backup remote-settings status
```

Die Grenzen werden mit `allow` gespeichert; ein erneutes `allow` ersetzt sie.

| Flag | Standard | Bedeutung |
|---|---|---|
| `--min-keep-within` | `1d` | Mitglieder können nicht kürzer als dies alle Archive behalten |
| `--min-keep-daily` | `7` | Mitglieder können nicht weniger tägliche Archive behalten |
| `--min-keep-weekly` | `4` | Mitglieder können nicht weniger wöchentliche Archive behalten |
| `--min-keep-monthly` | `0` | Mitglieder können nicht weniger monatliche Archive behalten |
| `--min-shrink-guard` | der globale Standard-Schwund-Schutz zum Zeitpunkt von `allow` (mindestens 1) | Mitglieder können den Schwund-Schutz nicht unter diesen Prozentwert setzen; er lässt sich nie abschalten |
| `--max-quiet` | `1h` | Mitglieder können nach einer Änderung nicht länger warten als dies |
| `--max-max-interval` | `1d` | Mitglieder können kein längeres max. Intervall setzen |

`allow` weist ein `--max-quiet` unter `60s` und ein `--max-max-interval` unter
`1h` ab: Unter diese festen unteren Grenzen kommen Mitglieder nie (Regel 3),
ein tieferes Maximum liesse ihnen also keinen Wert übrig. Grenzen unter diesen
Werten, die ein älteres blackup gespeichert hat, werden weiterhin geladen und
gelten bis zum nächsten `allow`.

**Wächterregeln** für jede Änderung, die ein Client sendet:

1. Nur Pools, in denen das anfragende Gerät laut Ledger des Hubs aktuell
   Mitglied ist. Globale Standardwerte bleiben dem Hub vorbehalten. Auf dem Hub
   wird der Pool über seine exakte ID benannt; der Client-Daemon akzeptiert auch
   einen Pool-Namen oder ein ID-Präfix (mindestens 4 Zeichen) und löst es auf,
   bevor er den Hub fragt.
2. Nur die Felder für Zeitverhalten, Aufbewahrung und Schwund-Schutz (dieselben
   wie bei `backup set`). `enable`, `disable`, `init` und `reindex` bleiben dem
   Hub vorbehalten.
3. Kein Wert unter seiner unteren Grenze, und der Schwund-Schutz lässt sich
   nicht abschalten (0 zählt als unter der Grenze). Das Zeitverhalten hat obere
   Grenzen, damit ein Mitglied Sicherungen nicht beliebig aufschieben kann:
   `quiet` höchstens `--max-quiet`, `max_interval` höchstens
   `--max-max-interval`. Zusätzliche feste untere Grenzen verhindern, dass ein
   Mitglied den Hub dauernd sichern lässt: `quiet` mindestens 60 s,
   `max_interval` mindestens 1 h. Jeder Zeitwert ist höchstens 10 Jahre, jede
   Anzahl behaltener Archive höchstens 10000 (das gilt auch für `backup set`
   und für die Grenzen des Hubs). Nur die Felder, die die Anfrage ändert,
   werden gegen die Grenzen geprüft: Ein Feld gleich seinem aktuell wirksamen
   Wert fällt vorher weg. Ein vom Hub-Admin ausserhalb der Grenzen gesetzter
   Wert blockiert also weder die unabhängige Änderung eines Mitglieds, noch
   lässt er eine Anfrage scheitern, die ihn nur wiederholt (eine solche Anfrage
   gelingt und ändert nichts). Ein Verstoss weist die ganze Anfrage ab; nichts
   wird teilweise angewendet.
4. Jede akzeptierte Änderung löst einen Hinweis über die konfigurierten Kanäle
   des Hubs aus (Titel "Backup settings of Projects changed", Text "laptop
   changed the backup settings of Projects: keep_daily 14 → 7") und wird mit
   Gerät, altem und neuem Wert im Backup-Log (Ergebnis `settings`) und im
   Hub-Log festgehalten. Der Hinweis ist einmalig: Startet der Hub vor der
   Zustellung neu, geht er verloren, aber beide Logs behalten die Änderung
   (jeder Kanal hält höchstens 500 nicht zugestellte Nachrichten; darüber
   fallen die ältesten Hinweise weg, Alarme nie). Ein Wert gleich dem aktuell
   wirksamen ist keine Änderung: Er wird nicht als Pool-Abweichung
   gespeichert, der Pool folgt also weiter den Standardwerten des Hubs. Pro
   Gerät und Pool werden höchstens 6 Änderungen pro Stunde angenommen;
   weitere werden abgewiesen ("try again later"), bis die Stunde um ist.
5. Der Hub verrät Mitgliedern nie das Sicherungsziel (Storage-Box-Host und
   -Benutzer).

Auf einem Client mit eingerichtetem Hub (`blackup backup remote set`,
Abschnitt 6):

```bash
blackup backup status --via-hub                    # the hub's backups of this device's pools, their settings, and whether they can be changed from here
blackup backup set Projects --via-hub --keep-daily 14
```

`--via-hub` braucht bei `backup set` einen Pool, und `--reset` gibt es nur auf
dem Hub. Die GUI ("Hub und Backup", "Backup-Einstellungen") macht dasselbe und
zeigt neben jedem Feld das erlaubte Minimum oder Maximum (siehe
[`gui.de.md`](gui.de.md)). Das Lesen des Backup-Zustands des Hubs über
`--via-hub` funktioniert auch mit `deny`; nur das Ändern von Einstellungen
braucht `allow`.

**Abschalten:** `blackup backup remote-settings deny` auf dem Hub wirkt ab
der nächsten Anfrage. Werte, die Mitglieder schon geändert haben, bleiben, wie
sie sind; mit `blackup backup status` prüfen und mit
`blackup backup set <pool> …` auf dem Hub zurücksetzen. Eine kaputte
`remote-settings.json` zählt für Mitglieder als `deny` (der Hub protokolliert
eine Warnung), bis sie repariert ist; `blackup backup remote-settings status`
auf dem Hub meldet dann den Fehler, und `allow` oder `deny` ersetzt die Datei.

Fehler:

- **"only changeable on the hub":** Der Hub hat den Schalter auf `deny`
  (Fehlercode `remote_settings_denied`). Text: "the backup settings can only be
  changed on the hub (there: blackup backup remote-settings allow)". Die GUI
  zeigt denselben Hinweis.
- **"hub too old":** Der Hub läuft mit einem älteren blackup ohne diese
  Funktion (Fehlercode `hub_unsupported`): "the hub runs an older blackup
  without this feature; update blackup on the hub". Den Hub mit
  `scripts/hub/setup.sh` aktualisieren ([`hub.de.md`](hub.de.md) Abschnitt 5).
- **"hub not reachable":** Der Client hat den Hub per SSH nicht erreicht, der
  Hub hat nicht innert 60 s geantwortet, oder seine Antwort war unlesbar ("the
  hub answered nonsense: …") (Fehlercode `hub_unreachable`). Die GUI sagt
  "Der Hub ist nicht erreichbar"; erneut versuchen, sobald der Hub
  wieder da ist.

## 5. Benachrichtigungen

*Schritt für Schritt: [Lass dir melden, wenn etwas nicht stimmt](guide/alerts.de.md)*

Normalerweise meldet nur der Hub (Kanäle sind nur dort eingerichtet). Jeder
Kanal ist unabhängig: eigene Zugangsdaten, eigener Ein/Aus-Schalter; ntfy und
Mail haben je eine eigene Auswahl der Ereignisarten
(`--events alarm,recovery,hint`, Standard alle), Kuma bekommt nur up/down. Fällt
ein Kanal aus, laufen die anderen und die Sicherung ungestört weiter.
`notify set` konfiguriert einen Kanal nur; eingeschaltet wird er mit
`blackup notify enable <channel>` und ausgeschaltet mit
`blackup notify disable <channel>` (die Einstellungen bleiben).

Geheimnisse (Topic, Token, Passwort, Push-URL) werden immer als **Datei** auf
dem Hub übergeben, die nur der Besitzer lesen darf (`chmod 600`, sonst lehnt
blackup sie ab). blackup merkt sich nur den Pfad, die Datei muss also dort
bleiben. Zum Beispiel:

```bash
mkdir -m 700 -p ~/.blackup-secrets
( umask 077; cat > ~/.blackup-secrets/smtp-password )   # paste, Enter, Ctrl-D
```

### ntfy (Handy-Push)

```bash
blackup notify set ntfy --generate-topic
blackup notify enable ntfy
```

`--generate-topic` erzeugt ein zufälliges Topic (ntfys Name für den Kanal)
(`blackup-` + 24 Zeichen) und zeigt es **einmal**. In der ntfy-App dieses Topic
auf dem Server `https://ntfy.sh` abonnieren. Das Topic ist das Geheimnis: Wer
es kennt, liest mit. Um ein eigenes Topic statt eines zufälligen zu nutzen:
`--topic-file <file>`; anderer Server: `--url` (nur `https://`; `http://` nur zu
`localhost`/`127.0.0.1`/`::1`, damit Topic und Token nie unverschlüsselt über
das Netz laufen; eine ältere `notify.json` mit einer anderen `http://`-URL
lädt nicht mehr: Alarm `notify:config-file`, dann
`notify set ntfy --url https://…`); geschützter Server: `--token-file <file>`.

ntfy bekommt bewusst nur **Titel und Zeit** (z. B. "Backup of Projects is
failing", "2026-10-10 03:10 UTC"), nie Dateinamen, Pfade oder Fehlertexte.
Details stehen in der Mail und in `blackup notify status`.
Alarme kommen mit hoher Priorität an.

### Mail

Ein eigenes Absender-Postfach auf deinem eigenen Mailserver, Anmeldung nur über
TLS:

```bash
blackup notify set mail --host smtp.example.org --port 587 --tls starttls \
  --user blackup@example.org --password-file ~/.blackup-secrets/smtp-password \
  --from blackup@example.org --to alerts@example.org
blackup notify enable mail
```

`--tls tls` für Port 465; `--to` darf mehrfach angegeben werden.

### Uptime Kuma

In Kuma einen Monitor vom Typ **Push** anlegen und sein **Intervall auf 30
Minuten** setzen. Die Push-URL (`https://kuma.example.org/api/push/TOKEN`)
enthält den Token, daher als Datei übergeben (wie bei ntfy nur `https://`,
`http://` nur zur eigenen Maschine):

```bash
( umask 077; cat > ~/.blackup-secrets/kuma-push-url )
blackup notify set kuma --push-url-file ~/.blackup-secrets/kuma-push-url
blackup notify enable kuma
```

Der Hub meldet seinen Gesamtzustand alle 10 Minuten (`--interval`) an Kuma und
zusätzlich sofort, wenn er sich ändert: `up`, solange kein Alarm ungelöst ist,
sonst `down` mit dem **Titel** des ältesten ungelösten Alarms ("… (+N more)").
Quittieren ändert daran nichts. So zeigt Kuma auch "Hub tot/offline" (kein Push
mehr), ohne Fehlalarme.

### Testen, Status, Alarme

```bash
blackup notify test              # to all enabled channels; result per channel
blackup notify test mail
blackup notify status            # channels (last success/error, queued messages) and unresolved alarms
blackup notify history --since 30d
blackup notify ack <id>          # mark as read
blackup notify ack --all
```

Was einen Alarm auslöst:

| Alarm | Schlüssel |
|---|---|
| Sicherung eines Pools länger als `alarm_after` `FAILING` | `backup:<pool-id>:failing` |
| Sicherung `CONFIG ERROR` | `backup:<pool-id>:config` |
| Status-Datei eines Pools unlesbar (Pool wird nicht gesichert) | `backup:<pool-id>:status` |
| Leer- oder Schwund-Schutz | `backup:<pool-id>:suspicious` |
| wenig Platz (unter `disk_min_free`) auf dem Pool- oder Zustandsordner | `disk:<mount point>` |
| `backup.json`/`notify.json` unlesbar, Alarm-Log kaputt | `backup:config-file`, `notify:config-file`, `notify:alarm-log` |
| Synchronisieren seit über 24 Stunden [pausiert](operation.de.md#6-pausieren) | `pause:device` |
| Syncthing 10 Minuten nach einer [Pause](operation.de.md#64-wenn-syncthing-nicht-wieder-startet) nicht zurück | `pause:syncthing` |

Die Backup-Alarme werden nach jedem Lauf und zusätzlich jede Minute neu
bewertet, auch während ein langer Lauf eines anderen Pools läuft. Der
Platz-Alarm heisst `Low disk space on <device>`; welcher Ordner betroffen ist,
steht nur im Text (Mail, `notify status`), nicht im Titel (ntfy).

Der Alarm für ein fehlschlagendes Backup nennt, seit wann es fehlschlägt (den
ersten fehlgeschlagenen Lauf): die GUI und `notify status` zeigen diesen
Beginn in der Ortszeit des Geräts, auf dem man nachschaut ("Problem seit …" in
der GUI, "since 2026-10-14 17:01: …" in `notify status`), die Mail in UTC
("since 2026-10-14 15:01 UTC: …"). ntfy zeigt nur den Titel und die Zeit des
Alarms. Der Hinweis "Gerät lange nicht gesehen" (unten) nennt ebenso, wann
das Gerät zuletzt gesehen wurde (GUI: "Zuletzt gesehen …"; sein Text nennt das
Alter, z. B. "last seen 15 days ago").

Jeder neue Alarm wird **genau einmal** gemeldet; ist die Ursache weg, folgt eine
Entwarnung ("Resolved: …"). Tritt er später wieder auf, ist das ein neuer
Alarm. Quittierte Alarme bleiben sichtbar, solange sie ungelöst sind.
Erinnerungen für nicht quittierte Alarme sind aus; einschalten mit
`blackup notify set --remind 1d` (aus: `--remind off`). Der Platz-Alarm
verschwindet erst, wenn 2 Prozentpunkte mehr frei sind als die Schwelle (kein
Flattern).

Allgemeine Einstellungen: `blackup notify set --alarm-after 6h
--disk-min-free 10%`.

**"Gerät lange nicht gesehen"** ist ein Hinweis, kein Alarm (er geht nie an
Kuma), pro Gerät und standardmässig aus:

```bash
blackup notify stale laptop 3d
blackup notify stale laptop off
```

Eine Nachricht, die ein Kanal nicht annimmt, wird nach 1 min, 5 min, 15 min,
danach stündlich wiederholt und nach 24 h aufgegeben (sichtbar in
`notify status`). Was beim Herunterfahren noch nicht zugestellt war, sendet der
Daemon nach dem Neustart (wenn jünger als 24 h); ein Neustart meldet nie etwas
doppelt.

Auf einem **Client** mit eingerichtetem Hub (Abschnitt 6, "Rezept: vom Laptop
über den Hub") zeigen `notify status`/`history` auch die Alarme des Hubs
(markiert mit `[hub]`), und `notify ack` quittiert sie dort. Der Client sieht
nur Alarme seiner eigenen Pools und die allgemeinen des Hubs
(Einstellungsdateien, Alarm-Log, Platz auf dem Zustandsordner).

## 6. Versionen und Wiederherstellen

*Schritt für Schritt: [Woher die Versionen kommen](guide/where-versions-come-from.de.md),
[Eine gelöschte Datei finden](guide/deleted-file.de.md),
[Eine ältere Version einer Datei holen](guide/older-version.de.md),
[Auf der Kommandozeile](guide/versions-command-line.de.md)*

Im Fenster findest du das im Tab "Frühere Versionen" eines Pools, siehe
[gui.de.md](gui.de.md#frühere-versionen). Es gibt vier Quellen früherer Stände:

| Quelle | ID | Wo |
|---|---|---|
| eigene Syncthing-Versionen (`.stversions`, Standard 7 Tage) | `local:<path>` | jedes Gerät |
| die Syncthing-Versionen des Hubs | `hub:<path>` | Client über den Hub |
| borg-Archive | `backup:<archive name>` | Hub; Client über den Hub |
| aktueller Stand | `current` | überall |

```bash
blackup pool versions <pool> <path>
```

- **Datei:** alle Versionen, neueste zuerst, mit ID, Änderungszeit, Grösse,
  Quelle. Bleibt eine Datei über viele Archive gleich, ist das **eine** Zeile
  (z. B. "in 38 backups, 2026-09-30 16:02 … 2026-10-09 16:02").
- **Ordner:** die Zeitpunkte, zu denen ein Stand existiert (jedes Archiv, dessen
  Inhalt bekannt ist, plus `current`), mit Anzahl der Dateien und Grösse.
- `<path>` ist relativ zum Pool-Ordner oder absolut darin; `.` ist der ganze
  Pool. Er muss nicht mehr existieren; gelöschte Dateien und Ordner sind der
  Hauptfall. blackup findet Umlaute auch in der jeweils anderen
  Unicode-Form (NFC/NFD, nur lateinische Buchstaben).

### Frühere Stände durchsehen

```bash
blackup pool browse <pool> [folder] [--at <time>] [--search <text>]
```

`pool browse` zeigt einen Ordner des Pools an, ohne dass du vorher einen Pfad
kennen musst, auch mit den gelöschten Dateien und Ordnern. Ohne `--at` siehst du
den Ordner, wie er jetzt auf diesem Gerät ist; mit `--at` so, wie er in der
neuesten Sicherung war, die zu diesem Zeitpunkt oder davor entstanden ist. Deren
ID wird mit ausgegeben, für `pool restore --version`:

```
$ blackup pool browse Projects notes --at "2026-12-20 12:00"
State of 2026-12-20 11:05 (backup:Projects-2026-12-20T10:05:00Z)
NAME        CHANGED           SIZE      NOTE
archive/    -                 12 files
budget.ods  2026-12-18 09:30  48.2 kB   Deleted before 2026-12-19 08:00
plan.md     2026-12-20 09:30  2.1 kB
```

(Beispiel.)

- Zeiten sind Ortszeit. Eine auf die Minute getippte Zeit (`2026-12-20 11:05`,
  `yesterday 18:00`) meint die ganze Minute. Tippst du die angezeigte Zeit ab,
  triffst du also genau den Stand, zu dem sie gehört.
- `--search <text>` sucht den Text in Namen und Pfaden, in allen Ordnern
  unterhalb von `[folder]`, ohne auf Gross- und Kleinschreibung oder die
  Unicode-Form zu achten; mit `--at` wird in jenem Stand gesucht. Es werden
  höchstens 200 Treffer gezeigt; gibt es mehr, steht das dabei.
- Ohne `--at` erscheinen ignorierte Dateien nicht; mit `--at` erscheint alles,
  was die Sicherung enthält. Eine Datei, welche die Ausschlussliste ausnimmt
  (`!/a/b` vor `/a`), erscheint samt dem ignorierten Ordner, in dem sie liegt;
  ein ignorierter Ordner, in dem zu viel liegt, um das herauszufinden, erscheint
  auf jeden Fall.
  Syncthings eigene Dateien erscheinen nie;
  symbolische Links sind als `link` aufgeführt.
- Eine Sicherung ohne Dateiliste wird ausgelassen: `--at` wählt sie nicht, und
  `pool browse` sagt, die Liste sei unvollständig. Dasselbe meldet es, wenn
  sich etwas in `.stversions` des Pools nicht lesen lässt
  ([was tun](operation.de.md#58-frühere-versionen)).

Die Spalte `NOTE`:

| Hinweis | Bedeutung |
|---|---|
| `Deleted <time>` | die Datei wurde zu dieser Zeit gelöscht. Steht nur da, wenn das sicher ist: Der Hub (oder dieses Gerät, wenn es selbst sichert) hat den letzten Stand der Datei nach der letzten Sicherung aufbewahrt, die sie noch enthält |
| `Deleted before <time>` | die Zeit der ersten Sicherung ohne die Datei; gelöscht wurde sie irgendwann davor |
| `Deleted` | sie ist weg, aber noch keine Sicherung sagt, seit wann |
| `Not on this device yet` | sie gehört zum Pool, ist hier aber noch nicht angekommen; nur ohne `--at` |

Mit `--at` heisst "gelöscht": Eine ältere Sicherung enthält die Datei, die
gezeigte nicht mehr.

### Wiederherstellen

```bash
blackup pool restore <pool> <path>... (--at <time> | --version <id>)
    [--to <folder> | --in-place | --beside] [--dry-run] [--yes]
```

- `--version <id>` nimmt genau diese Version aus `pool versions`.
- `--at <time>`: bei **Dateien** die neueste Version ≤ Zeit aus allen Quellen,
  bei **Ordnern** das letzte Archiv ≤ Zeit (ein konsistenter Gesamtstand).
  Zeitformate: `90s`, `15m`, `2h`, `3d` (so lange her), `2026-10-08 18:00`,
  `2026-10-08` (= 00:00, also der Stand zu Tagesbeginn), `today 14:00`,
  `yesterday 18:00` oder RFC 3339. Eine auf die Minute getippte Zeit meint die
  ganze Minute, wie bei `pool browse`. Bei einer einzelnen Datei unterscheiden
  sich die beiden: `pool browse --at` wählt immer eine Sicherung, `restore --at`
  richtet sich nach der Änderungszeit der Datei.
- Ohne `--to`/`--in-place`/`--beside` landet alles in einem **neuen** Ordner
  `~/blackup-restore/<pool>-<timestamp>/`, mit den Pfaden relativ zum Pool
  (konfigurierbar über `restore_dir` in `config.json`). Der Pool bleibt
  unverändert.
- `--to <folder>` muss leer sein oder noch nicht existieren und **ausserhalb aller
  Pools** dieses Geräts liegen, auch wenn ein Symlink dorthin führt: Was im
  Ordner eines Pools liegt, geht auf alle seine Geräte. Dasselbe gilt für
  `restore_dir`.
- Mehrere Pfade, Dateien und Ordner gemischt sind erlaubt; Ordner kommen
  rekursiv mit Struktur. Der ganze Pool (`.`) muss allein stehen.
- Am Ende: Ziel, Anzahl der Dateien/Ordner/Links, Bytes und was übersprungen
  wurde (mit Grund).
- Ist die Grösse der Wiederherstellung bekannt, prüft blackup vor dem
  Schreiben, ob am Ziel genug Platz frei ist (64 MiB bleiben als Reserve). Bei
  einer Version vom Hub kommt die Grösse aus der Liste auf diesem Gerät: zuerst
  `pool browse` oder `--dry-run` ausführen.
- Pro Pool läuft immer nur eine Wiederherstellung.
- Höchstens 1000 ausgelassene Einträge werden genannt, bei sehr langen Namen
  weniger, der Rest wird gezählt ("and N more").
- **`the pool folder … is not there (disk not connected?)`:** Der Ordner des
  Pools oder die Markierung `.stfolder` darin fehlt, zum Beispiel weil die Platte
  nicht eingehängt ist. Dann erscheint nichts als gelöscht, und in den Pool wird
  nichts geschrieben. Stände aus der Vergangenheit lassen sich weiterhin
  durchsehen, und die Wiederherstellung in einen Ordner ausserhalb des Pools
  (`--to` oder der Standard) funktioniert für Versionen aus der Sicherung oder
  vom Hub. Mit `--at` sagt das Ergebnis dann, dass die Versionen auf diesem
  Gerät nicht berücksichtigt wurden (`pool_folder_missing` mit `--json`): Das
  Wiederhergestellte kann älter sein als das, was im Ordner liegt.

### `--beside`: eine Kopie neben dem Original

```bash
blackup pool restore Projects notes/budget.ods --version backup:Projects-2026-12-18T08:30:00Z --beside
# → Copied next to the original: /home/you/projects/notes/budget_2026-12-18_09-30.ods
```

- Gilt für genau eine Datei oder einen Ordner, nicht für den ganzen Pool. (Eine im Fenster
  gemachte Kopie des ganzen Pools kommt in den Downloads-Ordner oder nach
  `restore_dir`, nie in einen Pool.)
- Der Name enthält die Zeit der Version (Ortszeit): bei einer Datei deren
  Änderungszeit, bei einem Ordner die Zeit des Stands. Sie steht vor der
  Dateiendung; ist der Name schon vergeben, folgen `_2`, `_3` usw.
  Überschrieben wird nie etwas.
- Die Kopie gehört zum Pool: **Sie geht an alle Geräte und in die Sicherung.**
  Ab 1 GB fragt blackup deshalb zuerst; `--yes` beantwortet die Frage (und ist
  ohne Terminal nötig).
- Sie erscheint vollständig oder gar nicht: Sie wird in `.stversions` entpackt,
  das Syncthing nicht synchronisiert, und in einem Schritt an ihren Platz
  verschoben. Was sich nicht sicher wiederherstellen lässt, wird weggelassen und
  genannt. Liegt `.stversions` auf einem anderen Dateisystem, nimm `--to`.
- Ein darüberliegender Ordner, den es nicht mehr gibt, wird wieder angelegt.

### `--dry-run`: was passieren würde

`--dry-run` schreibt nichts und geht mit jedem Ziel:

```
$ blackup pool restore Projects notes --version backup:Projects-2026-12-18T08:30:00Z --in-place --dry-run
Nothing is written now. A restore would do this:
  3 files come back
  2 files get their old content
  40 files are already the same
  1 file stays, although it did not exist then
Size: 120.0 kB (free: 90.0 GB)
It applies on all devices. The current state is kept as an earlier version on this device for up to 7 days, shorter if the file changes often.
```

(Auf Deutsch: 3 Dateien kommen zurück, 2 bekommen ihren alten Inhalt, 40 sind
schon gleich, 1 bleibt, obwohl es sie damals nicht gab. Die Änderung gilt auf
allen Geräten; der jetzige Stand bleibt auf diesem Gerät als frühere Version
erhalten.)

Genannt wird auch, was sich nicht wiederherstellen lässt und weshalb; mit
`--in-place` warnt die Ausgabe zudem, wenn die Synchronisation pausiert ist, der
Pool nicht synchron ist oder Konfliktkopien hat. Mit `--at` und einem Pfad sagt
die erste Zeile, welche Version gewählt wurde (`--at chooses …`); bei mehreren
Pfaden stützt sich die Wahl auf die Liste auf diesem Gerät, und die
Wiederherstellung kann anders wählen.

### Rezept: eine gelöschte Datei finden

```bash
blackup pool browse Projects --search budget        # where was it?
blackup pool versions Projects notes/budget.ods     # which versions are there?
blackup pool restore Projects notes/budget.ods --version backup:Projects-2026-12-18T08:30:00Z --in-place
```

### Rezept: eine Datei von gestern zurückholen

```bash
blackup pool versions Projects notes/plan.md
blackup pool restore Projects notes/plan.md --at "yesterday 18:00"
# → ~/blackup-restore/Projects-2026-10-09T18-00-00/notes/plan.md
diff ~/blackup-restore/Projects-2026-10-09T18-00-00/notes/plan.md ~/projects/notes/plan.md
```

Statt `--at` funktioniert auch eine ID aus der Liste, z. B.
`--version backup:Projects-2026-10-09T16:02:11Z` oder
`--version local:notes/plan~20261009-160211.md`.

### Rezept: einen gelöschten Ordner zurückholen

```bash
blackup pool versions Projects reports/2025       # points in time of the folder
blackup pool restore Projects reports/2025 --version backup:Projects-2026-10-08T22:00:05Z --in-place
```

Bist du unsicher, zuerst ohne `--in-place` in einen neuen Ordner
wiederherstellen und ansehen (oder `--dry-run` nehmen). `--at 2d` statt
`--version` nimmt das letzte Archiv von vor zwei Tagen.

### Rezept: den ganzen Pool-Stand in einen neuen Ordner

```bash
blackup pool restore Projects . --at "2026-10-08 18:00" --to ~/projects-october
```

### `--in-place`: was mit dem aktuellen Stand passiert

`--in-place` schreibt in den Pool zurück; Syncthing verteilt es an alle Geräte.

- Jede Datei, die ersetzt wird, verschiebt blackup zuerst nach
  `.stversions/<path>~YYYYMMDD-HHMMSS.<extension>` (Syncthing-Schema; ist der
  Name vergeben, die nächste freie Sekunde). Danach erscheint sie in
  `pool versions` als `local:`-Version. `.stversions` ist lokal, die ersetzte
  Version existiert also nur auf dem Gerät, auf dem du `restore` aufrufst.
  Sie bleibt höchstens so lange wie beim Pool mit `--keep-versions` eingestellt
  (Standard 7 Tage), kürzer, wenn sich die Datei oft ändert; bei `off` räumt sie
  nie jemand weg.
- Eine Datei, die schon gleich ist (gleiche Grösse und Änderungszeit; bei einem
  Link dasselbe Ziel), wird nicht neu geschrieben und als "already the same"
  gezählt. Eine Datei, die beschädigt wurde, ohne dass sich Grösse oder Zeit
  geändert haben, repariert `--in-place` deshalb nicht; hole sie mit `--to`.
- Neue Dateien werden zuerst vollständig unter einem temporären Namen angelegt
  und dann atomar umbenannt; der aktuelle Stand verschwindet nie vorher.
- Dateien, die im wiederhergestellten Stand nicht existieren, werden **nicht**
  gelöscht, auch neuere nicht. Ein bestehender Ordner bleibt; nur Dateien darin
  werden ersetzt. Das Ergebnis ist also kein exaktes Abbild von damals.
- Auch Dateien, die der Pool inzwischen ignoriert, kommen zurück, wenn der
  wiederhergestellte Stand sie enthält. Sie bleiben auf diesem Gerät: Syncthing
  verschickt ignorierte Dateien nicht.
- Bricht sie ab, sagt die Meldung, wie viele Dateien schon wiederhergestellt
  sind. Zum Abschliessen nochmals ausführen: Diese werden nicht noch einmal
  geschrieben.
- Liefert `--at` für eine Datei den aktuellen Stand, wird sie übersprungen
  ("already the current state").

### Rezept: vom Laptop über den Hub

Einmalig den Hub auf dem Laptop setzen (erzeugt den Wiederherstellungs-Schlüssel
`~/.ssh/blackup_restore`):

```bash
blackup backup remote set <hub>
```

Dann auf deiner Maschine in einem Checkout des Repositorys den Laptop auf dem
Hub berechtigen (`laptop` ist das SSH-Ziel des Laptops):

```bash
scripts/hub/allow-restore.sh <hub> --client laptop
```

Der Laptop muss ausserdem den **Host-Schlüssel des Hubs** kennen (blackup fragt
nie und bricht sonst mit "hub not reachable" ab). Prüfen und, wenn er fehlt,
einmal von Hand bestätigen:

```bash
ssh-keygen -F <host>      # shows nothing → host key missing
ssh -i ~/.ssh/blackup_restore -o IdentitiesOnly=yes -T <hub>
#   Compare the fingerprint with the hub's, confirm with "yes"; the error
#   message from remote-serve that follows is normal.
#   Test instance: -i ~/.blackup-test-home/remote/id_ed25519 … blackup-test@<host>
```

Ab jetzt zeigt `pool versions` auf dem Laptop auch die `hub:`- und
`backup:`-Versionen, und `pool restore` holt sie über den Hub (der Hub streamt
ein tar-Archiv, der Laptop entpackt es sicher). Der Laptop darf nur Pools
sehen, in denen er aktuell Mitglied ist; wird er aus dem Pool entfernt, ist der
Zugriff sofort weg. Mehr ist mit diesem Schlüssel auf dem Hub nicht möglich
(keine Shell). Details: [`hub.de.md`](hub.de.md) Abschnitt 8.2.

`blackup backup remote show` zeigt Hub und Schlüssel, `backup remote clear`
hört auf, den Hub zu fragen. Zum Aussperren: `allow-restore.sh … --client laptop --remove`.

### Blättern und Wiederherstellen ohne Hub

*Schritt für Schritt: [Ohne den Hub](guide/without-the-hub.de.md)*

Ein Client behält für jeden Pool eine Kopie des Katalogs seines Hubs. Er holt
sie, wenn du `pool browse` aufrufst, und auch bei einem `--dry-run` oder einem
`--beside` ohne `--yes` mit einer Version vom Hub (höchstens einmal pro Minute;
die Liste der Sicherungen wird nur neu übertragen, wenn sie sich geändert hat).
Ist der Hub nicht erreichbar (auch: Host-Schlüssel unbekannt, siehe oben):

- `pool browse` funktioniert samt `--at` und `--search` aus dieser Kopie weiter
  und sagt auf der Fehlerausgabe, von wann sie ist: "the hub does not answer;
  try again when it can be reached (the list is from 2026-12-28 18:45)". Das
  Datum ist das der neuesten Sicherung in der Liste, nicht der Zeitpunkt, zu dem
  sie geholt wurde.
- Was auf diesem Gerät liegt, lässt sich wie gewohnt wiederherstellen
  (`--version current`, `--version local:…`). Für `hub:`- und
  `backup:`-Versionen braucht es den Hub.
- `restore --at` bricht ab, weil es sonst stillschweigend einen älteren lokalen
  Stand nehmen würde.
- `pool versions` zeigt die lokalen Versionen mit einem Hinweis.

Gibt es noch keine Kopie, ist kein Hub eingerichtet oder ist der Hub älter als
v0.8.0, zeigt `pool browse` den Ordner, wie er jetzt ist, und was dieses Gerät
aufbewahrt hat (auch gelöschte Ordner, zusammengesetzt aus den darunter
aufbewahrten Dateien), aber keine früheren Stände. Weshalb, steht in einer Zeile
auf der Fehlerausgabe.

## 7. Notfälle: borg direkt benutzen

*Schritt für Schritt: [Notfall: an die Dateien ohne blackup](guide/emergency.de.md)*

### Auf dem Hub

```bash
eval "$(blackup backup env Projects)"
borg list                                   # archives
borg list ::Projects-2026-10-09T16:02:11Z notes/
mkdir /tmp/r && cd /tmp/r && borg extract ::Projects-2026-10-09T16:02:11Z notes/plan.md
mkdir -p /tmp/mnt && borg mount :: /tmp/mnt && ls /tmp/mnt; borg umount /tmp/mnt
```

`backup env` gibt `export`-Zeilen aus: `BORG_REPO`, `BORG_BASE_DIR` (blackups
eigener Cache), `BORG_PASSCOMMAND` (liest die Passphrase-Datei) und für eine
Storage Box zusätzlich `BORG_RSH` (Hub-Schlüssel, nur bekannte Host-Schlüssel)
und `BORG_REMOTE_PATH=borg-1.4`. Die Passphrase selbst ist nicht darin. borg
liegt in `~/.local/bin/borg` des Dienstbenutzers. Pfade im Archiv sind relativ
zum Pool-Ordner (ohne `./`); `borg extract` schreibt ins aktuelle
Verzeichnis, rufe es also **nicht** im Pool-Ordner auf. `borg mount`
(Archive als Ordner einhängen) braucht FUSE (`fusermount`).

Vorsicht: Solange dein eigenes borg (besonders `borg mount`) das Repository
hält, scheitert in der Zwischenzeit ein Sicherungslauf (`FAILING`, neuer
Versuch nach dem Backoff). Zuerst `blackup backup status` prüfen (nicht
`RUNNING`) und danach zügig `borg umount` ausführen. Nie `borg break-lock`,
während blackup läuft.

### Ohne den Hub (Hub weg, neu eingerichtet, von einer anderen Maschine)

Was du brauchst: die **Passphrase** aus dem Passwortmanager, ein **borg-1.4-Binary**
und einen **SSH-Schlüssel**, den der Sub-Account akzeptiert.

1. borg 1.4 als Standalone-Binary besorgen (nicht das apt-Paket von Ubuntu, das
   1.2 ist): `borg-linux-glibc231-x86_64` aus dem GitHub-Release 1.4.5, gegen
   die SHA256-Summe in `scripts/hub/lib.sh` (`BORG_SHA256`) oder die
   GPG-Signatur prüfen, `chmod +x`, z. B. als `~/.local/bin/borg`.
2. SSH-Zugang: ein eigener Schlüssel, der in
   `<subdir>/.ssh/authorized_keys` des Sub-Accounts steht (z. B. der des
   Laptops). Um einen neuen über den Hauptaccount hinzuzufügen: die Datei mit
   `sftp -P 23 uNNNNNN@uNNNNNN.your-storagebox.de` herunterladen
   (Passwort des Hauptaccounts), die eigene `.pub`-Zeile anhängen, wieder
   hochladen, Rechte 600 (`chmod 600 …` in sftp); die anderen Zeilen bleiben.
3. Die Umgebung setzen und lesen:

   ```bash
   export BORG_RSH='ssh -i ~/.ssh/<own-key>'
   export BORG_REMOTE_PATH=borg-1.4
   ssh -p 23 -i ~/.ssh/<own-key> u000000-sub0@u000000-sub0.your-storagebox.de ls blackup   # test: blackup-test
   #   → one folder per pool (pool ID); which ID belongs to which pool is shown by
   #     `blackup pool list --json` or the archive name in `borg list`
   export BORG_REPO='ssh://u000000-sub0@u000000-sub0.your-storagebox.de:23/./blackup/<pool-id>'   # test: ./blackup-test/
   read -rs BORG_PASSPHRASE && export BORG_PASSPHRASE   # paste the passphrase (not into the history)
   borg list
   borg extract ::<archive> [<path>…]
   ```

4. Nur wenn borg den Schlüssel des Repositorys nicht lesen kann (Repository
   beschädigt): `borg key import --paper "$BORG_REPO"` und den Papierschlüssel
   aus dem Passwortmanager eintippen. Bei `repokey` liegt der Schlüssel sonst im
   Repository; die Passphrase genügt.

## 8. Grenzen

*Schritt für Schritt: [Grenzen](guide/limits.de.md)*

- **Der Hub ist die einzige Sicherungsquelle.** Ist er lange aus, wird nichts
  gesichert; Kuma meldet das (keine Pushes mehr).
- **Wer den Hub übernimmt,** kann die Sicherungen lesen und mit dem
  Storage-Box-Schlüssel löschen (die Passphrase liegt auf dem Hub; bewusst
  akzeptiert, nicht append-only).
- **Gemeinsamer Sub-Account:** Der Hub-Schlüssel kann im ganzen Sub-Account
  schreiben, auch dort, wo neben dem Backup andere Daten liegen.
- **Konsistenz:** Die Sicherung entsteht, während Syncthing möglicherweise
  schreibt; Ruhezeit und Vollständigkeit helfen, ein konsistenter Stand ist nur
  ohne `partial_sync` garantiert. Git-Repos werden als Dateien gesichert.
- **Ein gestohlener Client** mit einem Wiederherstellungs-Schlüssel kann die
  Pools lesen, in denen er Mitglied ist (was er ohnehin kann). Abhilfe: das
  Gerät mit `blackup pool remove` entfernen.
- **Hub nicht erreichbar:** Auf dem Client lassen sich nur lokale Versionen
  wiederherstellen ([siehe oben](#blättern-und-wiederherstellen-ohne-hub)).
  `status`/`notify status` warten dann bis zu 15 s auf den Hub.
- **Wiederherstellen wartet auf eine laufende Sicherung** (ein borg pro Gerät);
  die erste Sicherung eines grossen Pools kann Stunden dauern. Die CLI sagt,
  worauf sie wartet.
- **Der Leer-Schutz prüft stündlich:** Dass ein geleerter Ordner wieder Dateien
  hat, bemerkt der Hub bis zu 1 h später (`backup run` sofort).
- **NFC/NFD-Ausweichlösung** nur für lateinische Buchstaben mit einem Akzent
  (U+00C0 bis U+017F); andere Schriften findet `pool versions` nur so, wie sie
  getippt wurden.
- **ntfy** zeigt nur Titel und Zeit, **Kuma** nur den Alarmtitel; Details per
  Mail oder `notify status`.
- **Platz auf der Storage Box** wird nicht gezielt geprüft: Ist sie voll,
  scheitert `borg create` (`FAILING`, Alarm nach `alarm_after`).
- **Ein Pool-Ordner auf einem anderen Dateisystem** als der Zustandsordner des
  Hubs: Clients sehen dessen Platz-Alarm nicht (nur auf dem Hub und über die
  Kanäle).
- **Mitglieder können die Aufbewahrung senken,** bis zu den Grenzen des Hubs,
  sobald der Hub-Admin `allow` gesetzt hat (Abschnitt 4.1); der Standard `deny`
  und der Hinweis bei jeder Änderung wirken dem entgegen.
- **Ersetzte Versionen** aus einer Wiederherstellung an Ort und Stelle
  existieren nur lokal in `.stversions` und verfallen nach der Aufbewahrung des
  Pools (`pool set --keep-versions`).
- **Nach einer Wiederherstellung aus einer Sicherung** hat die Änderungszeit nur
  noch ganze Sekunden. blackup behandelt die Datei weiterhin als dieselbe
  Version, für die nächste Sicherung hat sie sich aber geändert.
- **Hardlinks** überträgt Syncthing nicht. Eine Sicherung enthält deshalb nur
  solche, die auf dem sichernden Gerät selbst angelegt wurden. Stehen mehrere Namen derselben Datei unter den wiederhergestellten
  Pfaden, bekommt einer den Inhalt; die anderen werden abgelehnt und genannt.
- **Zwischen zwei Sicherungen:** Was dazwischen entstanden und wieder gelöscht
  worden ist, findet sich nur, wenn dieses Gerät oder der Hub eine Version davon
  aufbewahrt hat. Prüfsummen gibt es nicht: Eine Änderung, bei der Grösse und
  Änderungszeit gleich bleiben, gilt nicht als neue Version.
- **`pool browse` und ignorierte Dateien:** Während die Synchronisation pausiert
  ist, oder wenn Syncthing die Dateien des Pools nicht auflisten kann, können auf
  diesem Gerät ignorierte Dateien erscheinen. Die Dateizahl eines Ordners kann
  Dateien mitzählen, die dieses Gerät ignoriert und ein anderes Mitglied noch
  teilt.
- **Speicherbedarf bei sehr grossen Pools:** Die Listen liegen im
  Arbeitsspeicher, solange sie gebraucht werden. Bei 500 000 Dateien in einem
  Pool braucht der Daemon für `pool browse` und den Explorer bis zu etwa 1 GiB,
  auf dem sichernden Gerät und auf jedem, das blättert. Was vom Pool-Ordner
  gelesen wurde, wird nach einigen Sekunden freigegeben, die zusammengeführten
  Listen aller Sicherungen bleiben.
- **Pfade über 4096 Bytes oder 512 Ebenen** und Links mit einem längeren Ziel
  stehen nicht in den Listen. Die Liste gilt dann als unvollständig (bis keine Sicherung
  mehr einen solchen Pfad hat und `backup reindex` gelaufen ist), das Log des Hubs sagt, wie viele fehlen, und
  in der Sicherung sind sie trotzdem.
