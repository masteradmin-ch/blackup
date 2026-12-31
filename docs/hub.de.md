# Den Hub einrichten und betreiben

> **Hinweis:** Dies ist die deutsche Übersetzung von [hub.md](hub.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

Diese Seite ist für den Betreiber des Hubs: des immer laufenden Mitglieds, das
eine Kopie jedes Pools hält, die Pools mit borg sichert und Clients daraus
wiederherstellen lässt. Wer einen Hub einrichtet, liest sie von oben nach
unten. ["Produktiv einrichten"](#produktiv-einrichten) listet alle Schritte der
Reihe nach; die Abschnitte danach erklären jeden Schritt. Die Sicherungsregeln,
die Alarme und die Rezepte zum Wiederherstellen stehen in
[`backup.de.md`](backup.de.md). Das Aktualisieren aller Geräte, auch des Hubs,
steht in [`operation.de.md`](operation.de.md).

> **Platzhalter auf dieser Seite**
>
> | Platzhalter | Bedeutung |
> |---|---|
> | `<hub>` | SSH-Ziel des Dienstbenutzers der Instanz: `blackup@<host>` (Produktion) oder `blackup-test@<host>` (Testinstanz) |
> | `<host>` | die Hub-Maschine |
> | `<admin>` | ein Konto auf der Hub-Maschine mit passwortlosem `sudo`, nur für `create-service-user.sh` nötig |
> | `<client>` | SSH-Ziel eines Clients oder `local` für die Maschine, auf der das Skript läuft |
> | `<pool>` | ein Pool-Name |
>
> Jedes Hub-Skript nimmt zusätzlich `--jump <jump-host>` für einen Hub, den die
> Maschine, auf der es läuft, nur über einen anderen SSH-Host erreicht. Die
> Beispiele lassen es weg.

**Wo was läuft:** Die Hub-Skripte (`scripts/hub/*.sh`) laufen auf deiner
eigenen Maschine in einem Checkout dieses Repositorys und erreichen den Hub
per SSH. `setup.sh` baut blackup aus diesem Checkout (`make build`, Go muss
also installiert sein); darum zuerst den Release-Tag auschecken, der laufen
soll, z. B. `git checkout v0.8.1`. Die `blackup`-Befehle laufen dort, wo der
jeweilige Schritt es sagt: auf einem Client oder auf dem Hub selbst nach
`ssh <hub>`.

## 1. Was der Hub ist

*Schritt für Schritt: [Brauche ich einen Hub?](guide/need-a-hub.de.md)*

Der Hub ist ein **gewöhnliches Pool-Mitglied**, das immer läuft und unter einer
festen Adresse erreichbar ist. Der Code kennt kein Hub-Konzept: Er ist ein
reguläres Gerät (Standardname `hub`), auf dem blackup als systemd-User-Dienst
mit Linger läuft. Er hat eine eigene lokale Kopie jedes Pools, in dem er
Mitglied ist, und gibt seine feste Adresse über das Pool-Ledger bekannt
(`blackup device addresses set …`); Discovery und Relays bleiben zusätzlich
aktiv.

Der Hub läuft als unprivilegierter Dienstbenutzer (`blackup`, bei der
Testinstanz `blackup-test`). Nur `create-service-user.sh` braucht
Admin-Rechte, und das nur einmal (Abschnitt 2).

> **Restrisiko "der Hub hält Klartext und das Geheimnis":** Wer die
> Hub-Maschine übernimmt, hat alle Dateien der Pools, in denen der Hub ist,
> und kann dort Geräte aufnehmen und entfernen. Bewusst akzeptiert. Im Notfall
> den Hub auf einem Mitglied mit `blackup pool remove <pool> hub` entfernen;
> das erneuert das Geheimnis.

<a id="produktiv-einrichten"></a>

### Produktiv einrichten

Die Reihenfolge für die Produktivinstanz. Für eine Testinstanz den Benutzer
`blackup-test` nehmen und bei jedem Skript `--instance test` ergänzen.

1. **Clients:** blackup auf jedem Client mit `scripts/install.sh`
   installieren (siehe [`gui.de.md`](gui.de.md#installieren-und-aktualisieren))
   und den Pool erstellen oder ihm beitreten (`blackup pool create …`,
   `blackup pool join …`).
2. **Dienstbenutzer** (einmalig, als Admin mit passwortlosem `sudo`,
   Abschnitt 2):
   `scripts/hub/create-service-user.sh <admin>@<host>`
3. **Instanz** (als Dienstbenutzer, Abschnitt 2):
   `scripts/hub/setup.sh <hub>`
4. **Pools zum Hub** (pro Pool, auf einem Mitglied, Abschnitt 3):
   `blackup pool invite <pool> | scripts/hub/join.sh <hub>`;
   warten, bis `blackup pool show <pool>` den Hub als Mitglied zeigt.
5. **Sicherungsziel** (in einem echten Terminal, Abschnitt 8.1):
   `scripts/hub/backup-setup.sh <hub> --storagebox uNNNNNN-subN --subdir <base-directory>`;
   die Passphrase sofort in den Passwortmanager legen.
6. **Auf dem Hub** (`ssh <hub>`): pro Pool `blackup backup enable <pool>`
   (Papierschlüssel in den Passwortmanager), danach die
   Benachrichtigungskanäle einrichten, einschalten und testen (Abschnitt 8.1,
   im Detail [`backup.de.md`](backup.de.md) Abschnitt 5).
7. **Wiederherstellen von einem Client** (pro Client, Abschnitt 8.2): auf dem
   Client `blackup backup remote set <hub>` ausführen und den
   Host-Schlüssel des Hubs einmal bestätigen (der Client muss den Hub per
   `ssh` erreichen, falls nötig über einen Alias in `~/.ssh/config`), danach
   auf deiner Maschine
   `scripts/hub/allow-restore.sh <hub> --client <client>`;
   Test: `blackup pool versions <pool> .` auf dem Client.
8. **Optional:** den Mitgliedern erlauben, die Backup-Einstellungen des Hubs
   für ihre Pools zu ändern (Abschnitt 8.6).

## 2. Einrichten

*Schritt für Schritt: [Einen Hub einrichten](guide/set-up-a-hub.de.md)*

Auf deiner Maschine im Repository:

```bash
# once, as an admin (passwordless sudo): service user, linger, ufw, SSH key
scripts/hub/create-service-user.sh <admin>@<host>                   # prod: user blackup, port 22000
scripts/hub/create-service-user.sh <admin>@<host> --instance test   # test: user blackup-test, port 22001

# afterwards everything as the service user, without sudo
scripts/hub/setup.sh blackup@<host>                                 # production instance (port 22000)
scripts/hub/setup.sh blackup-test@<host> --instance test            # test instance (port 22001)
scripts/hub/setup.sh <hub> --dry-run                                # only show what would happen
```

### Dienstbenutzer

`create-service-user.sh <admin>@<host> [--instance prod|test]` läuft einmalig
als Admin. Es:

- legt den Dienstbenutzer an (`blackup` oder `blackup-test`; `--user
  blackup-<suffix>` für eine weitere Instanz, andere Namen werden abgelehnt),
  mit gesperrtem Passwort, ohne `sudo` und nicht in der Gruppe `docker`. Der
  neue Benutzer erhält UID = GID = die kleinste ID ab 2000, die weder von
  einem Konto noch einer Gruppe noch einem **laufenden Prozess** belegt ist
  (Container-Prozesse haben UIDs, die nicht in `/etc/passwd` stehen);
- aktiviert Linger, damit die Dienste des Benutzers ohne Anmeldung laufen;
- öffnet den Instanz-Port in ufw (nur Regeln mit dem Kommentar `blackup`);
- trägt den öffentlichen SSH-Schlüssel der Maschine, die die letzte
  SSH-Verbindung aufbaut (mit `--jump` der Jump-Host, sonst diese Maschine),
  in die `authorized_keys` des Benutzers ein. Es nimmt den ersten Eintrag der
  `IdentityFile`-Liste aus `ssh -G <service-user>@<host>`, dessen privater
  Schlüssel existiert und dessen öffentlicher Schlüssel vom Typ `ssh-ed25519`
  oder `ssh-rsa` ist, gelesen aus der danebenliegenden `.pub` oder, wenn die
  fehlt, per `ssh-keygen -y` aus dem unverschlüsselten Schlüssel abgeleitet
  (so funktioniert ein `IdentityFile ~/.ssh/hub_key` aus `ssh_config` auch
  ohne `hub_key.pub`; ohne Eintrag liefert ssh seine Vorgaben `id_rsa`,
  `id_ecdsa`, `id_ecdsa_sk`, `id_ed25519`, `id_ed25519_sk`, und ein
  ECDSA-Schlüssel wird übersprungen), dann `~/.ssh/id_ed25519` oder `id_rsa`.
  `--key <file>` übersteuert die Wahl. Die Ausgabe nennt den gewählten
  Schlüssel; vorhandene Zeilen in `authorized_keys` bleiben, und ein
  wiederholter Lauf fügt nur hinzu;
- meldet sich von genau dieser Maschine mit
  `ssh -o BatchMode=yes <service-user>@<host> true` an und gibt eine Warnung
  mit Hinweis auf `--key` aus, wenn das scheitert (kein Abbruch);
- prüft am Ende, dass der Benutzer kein `sudo` hat.

**Sicherheitshinweis:** Der Dienstbenutzer ist der Normalfall: kein `sudo`,
nicht in der Gruppe `docker`, Passwort gesperrt, eigenes Home und eigener
`systemd --user`-Manager. Ein Fehler in Syncthing oder blackup bleibt damit im
Home des Dienstbenutzers; andere Container und Dienste auf der Maschine sind
nicht erreichbar. Test und Produktion haben je einen eigenen Benutzer und
teilen keine Dateien oder Schlüssel. `setup.sh` warnt, wenn der angemeldete
Hub-Benutzer in einer der Gruppen `sudo`, `admin`, `wheel`, `docker`, `lxd`,
`disk` oder `root` ist (dieselbe Liste, die `create-service-user.sh`
ablehnt).

### Instanz

`setup.sh <hub>` läuft als Dienstbenutzer. Weitere Optionen: `--address <ip>`
(sonst die IPv4, mit der der Hub ins Internet geht; eine IPv6-Adresse wird in
den URLs automatisch in `[…]` gesetzt) und `--name <device-name>` (ein
neuer Hub heisst ohne die Option `hub` oder `hub-test`; ein bestehender behält
seinen Namen).

Das Skript baut blackup (linux/amd64) aus deinem Checkout, lädt Syncthing
v2.1.3 mit einer festgenagelten SHA256-Summe herunter (Cache
`~/.cache/blackup-hub`), kopiert beide Binaries auf den Hub (base64-kodiert
über dieselbe SSH-Verbindung wie die anderen Befehle, das funktioniert also
auch durch einen Jump-Host) und setzt in `config.json` nur die eigenen
Schlüssel; andere Einstellungen bleiben. Eine Datei `managed-by` neben
`config.json` markiert die Instanz: `blackup update` verweigert dort und nennt
stattdessen `setup.sh`, ebenso der Hinweis auf eine neue Version. Bei der Testinstanz werden
`listen_addresses`, `default_pool_dir` und `restore_dir` bei jedem Lauf neu
gesetzt, sodass ein Test-Hub nie `~/blackup` oder `~/blackup-restore` berührt
(`restore_dir` liegt nicht unter dem Pool-Ordner, sodass kein Pool darauf
liegen kann). Danach installiert es die systemd-User-Unit aus
`packaging/systemd/blackup.service.in` (`TimeoutStopSec=120`: Der Daemon
braucht bis zu ~50 s zum Stoppen, API 5 s, borg-Checkpoint nach SIGINT bis zu
35 s, dann Syncthing 10 s), prüft, dass Linger aktiviert ist (sonst bricht es
mit einem Hinweis auf `create-service-user.sh` ab; ufw und Linger sind nicht
Sache von `setup.sh`), startet den Dienst, gibt die feste Adresse bekannt
(`tcp://` und `quic://`) und zeigt Version, Adressen und `status`. Am Ende
prüft es von deiner Maschine aus per TCP, ob der Port erreichbar ist.

| | prod | test |
|---|---|---|
| Binaries | `~/.local/bin` | `~/.blackup-test-home/bin` |
| Konfiguration | `~/.config/blackup/config.json` | `~/.blackup-test-home/config.json` |
| Zustand | `~/.local/state/blackup` | `~/.blackup-test-home` |
| Unit | `blackup.service` | `blackup-test.service` (`BLACKUP_HOME=%h/.blackup-test-home`) |
| Port | 22000 | 22001 (`listen_addresses`, plus Relay-Listener `dynamic+https://relays.syncthing.net/endpoint`) |
| Pools ohne `--path` | `~/blackup/<pool>` | `~/blackup-test/<pool>` (`default_pool_dir`) |
| Wiederherstellen ohne `--to` | `~/blackup-restore` | `~/.blackup-test-home/restore` (`restore_dir`) |

Nötig auf dem Hub: Python 3 (um `config.json` zu schreiben), `base64`,
`systemd`.

**Firewall des Anbieters:** Filtert der Hosting-Anbieter den Verkehr vor der
Maschine, den Instanz-Port auch dort öffnen (TCP und UDP). `setup.sh` warnt,
wenn der Port von aussen nicht erreichbar ist, ändert aber nie eine
Anbieter-Firewall; ufw-Regeln auf der Maschine verwaltet allein
`create-service-user.sh`.

## 3. Einen Pool zum Hub hinzufügen

Auf einem Mitglied des Pools:

```bash
blackup pool invite <pool> | scripts/hub/join.sh <hub>
blackup pool invite <pool> | scripts/hub/join.sh blackup-test@<host> --instance test
```

`join.sh` liest den Einladungscode von der Standardeingabe (interaktiv fragt es
danach) und führt auf dem Hub `blackup pool join -` aus; der Code steht nie in
einer Kommandozeile, weder lokal noch auf dem Hub. Danach zeigt es
`blackup pool list` (das Skript kennt den Pool-Namen nicht). Ist der Name auf
dem Hub schon vergeben: `--local-name <name>`.

Alternativ von Hand auf dem Hub:

```bash
ssh <hub>
blackup pool join -          # paste the code, Enter
```

Der Pool landet in `<default_pool_dir>/<pool name>`, also standardmässig in
`~/blackup/<pool name>` (Testinstanz: `~/blackup-test/<pool name>`).

> **Vorsicht auf Entwicklungsmaschinen:** `~/blackup` ist nur der Standard. Auf
> einer Maschine, auf der `~/blackup` schon etwas anderes ist (oft der Checkout
> dieses Repositorys), vor dem ersten Beitritt ohne `--path`
> `default_pool_dir` in `config.json` auf einen anderen absoluten Pfad setzen
> oder immer `--path` angeben.

## 4. Einen Pool vom Hub entfernen

*Schritt für Schritt: [Den Hub pflegen](guide/look-after-the-hub.de.md)*

- Auf einem anderen Mitglied: `blackup pool remove <pool> hub` entfernt den Hub
  und erneuert das Geheimnis (er kommt mit dem alten Code nicht wieder hinein).
- Auf dem Hub selbst: `blackup pool leave <pool>`; die Dateien bleiben im
  Pool-Ordner.

## 5. blackup und Syncthing aktualisieren

*Schritt für Schritt: [Den Hub pflegen](guide/look-after-the-hub.de.md)*

**blackup aktualisieren:**

1. In deinem Checkout den neuen Release-Tag auschecken (`git fetch --tags &&
   git checkout vX.Y.Z`). `setup.sh` baut aus dem Arbeitsverzeichnis, und die
   Version, die der Hub zeigt, kommt aus `git describe`.
2. `scripts/hub/setup.sh <hub>` mit denselben Optionen wie beim ersten Mal
   erneut ausführen (es setzt den Gerätenamen nur mit `--name`; ein neuer Hub
   heisst ohne die Option `hub` oder `hub-test`, ein bestehender behält seinen
   Namen). Es ersetzt die Binaries und die Unit und startet den Dienst neu;
   Konfiguration und Pool-Daten bleiben. Änderungen an der Unit-Vorlage
   erreichen den Hub nur mit diesem Lauf.
3. Danach die Clients nacheinander aktualisieren, dort mit "Jetzt aktualisieren" im
   Fenster oder `blackup update` ([operation.de.md, Abschnitt 2.1](operation.de.md#21-clients)).

Zuerst den Hub aktualisieren: Funktionen, die Clients über den Hub nutzen,
brauchen einen Hub, der sie hat. Zum Beispiel beantwortet ein älterer Hub eine
Anfrage, seine Backup-Einstellungen zu lesen oder zu ändern (neu in v0.4.0),
mit "the hub runs an older blackup without this feature; update blackup on the
hub". Der vollständige Ablauf für alle Geräte, auch das Upgrade von v0.3 auf
v0.4, steht in [`operation.de.md`](operation.de.md).

**v0.7.0 und v0.8.0 nebeneinander** (betrifft die früheren Versionen, nicht die
Synchronisation):

| Hub | Client | Was geht |
|---|---|---|
| v0.7.0 | v0.8.0 | `pool versions` und `pool restore` wie bisher, auch vom Hub; `--beside` braucht bei einer Version vom Hub `--yes`, weil deren Grösse nicht bekannt ist, und `--dry-run` kann dafür keine Vorschau zeigen. `pool browse` zeigt nur den jetzigen Ordner mit den Versionen dieses Geräts, keine früheren Stände, und verlangt ein Update des Hubs |
| v0.8.0 | v0.7.0 | `pool versions` und `pool restore` wie bisher; `pool browse` und `--beside` gibt es erst, wenn der Client aktualisiert ist |

**v0.8.0 und v0.8.1 nebeneinander** (betrifft [ignorierte
Dateien](guide/ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst)
in einem Ordner, der auf einem anderen Gerät gelöscht, umbenannt oder verschoben
wird; jedes Gerät schützt nur seine eigenen, und erst, wenn es selbst
aktualisiert ist):

| Hub | Client | Was geht |
|---|---|---|
| v0.8.0 | v0.8.1 | der Client behält seine ignorierten Dateien; der Hub löscht seine weiterhin endgültig |
| v0.8.1 | v0.8.0 | der Hub behält seine ignorierten Dateien; der Client löscht seine weiterhin endgültig |

**Syncthing-Upgrade:** bewusst eine Code-Änderung per PR:

1. `ST_VERSION` und `ST_SHA256` in `scripts/hub/lib.sh` ändern. Die Summe
   steht in der `sha256sum.txt.asc` des Releases, Zeile
   `syncthing-linux-amd64-<version>.tar.gz`. **Zuerst die Signatur dieser Datei
   prüfen**, sonst ist die Summe nur so vertrauenswürdig wie der Download
   selbst: `sha256sum.txt.asc` herunterladen, Syncthings Release-Signaturschlüssel
   importieren (siehe <https://syncthing.net/security/>) und
   `gpg --verify sha256sum.txt.asc` ausführen; die Summe nur bei "Good
   signature" übernehmen.
2. `SYNCTHING_VERSION` in `.github/workflows/ci.yml` (Integrationstests, nur
   über `workflow_dispatch`)
   entsprechend anpassen.
3. Integrationstests grün (lokal `make integration`), dann `setup.sh` erneut
   ausführen.

## 6. Diagnose

*Schritt für Schritt: [Den Hub pflegen](guide/look-after-the-hub.de.md)*

Auf dem Hub (`ssh <hub>`; Testinstanz: `-u blackup-test` und
`export BLACKUP_HOME=~/.blackup-test-home`, Binary unter
`~/.blackup-test-home/bin`):

```bash
journalctl --user -u blackup -f           # service log
systemctl --user status blackup
blackup status                            # daemon, Syncthing, pools, device ID
blackup device addresses                  # announced fixed addresses
blackup pool show <pool>                  # members, sync state per member
blackup pool pending <pool> --device hub  # what the hub still lacks (on a member)
blackup stats                             # transfer statistics
```

Als Admin geht auch `sudo -u blackup -H ~blackup/.local/bin/blackup status`,
ohne vorangestelltes `XDG_RUNTIME_DIR=`: Ohne die Variable findet die CLI den
Socket des Daemons in `/run/user/<uid>` (siehe
[`operation.de.md`, 3.3](operation.de.md#33-umgebungsvariablen)).

Kommt der Hub nicht hoch: `ss -tulpn | grep 2200`, `ufw status` (als Admin),
die Firewall des Anbieters prüfen. Ohne erreichbaren Port arbeitet der Hub
ohnehin über Relays, nur langsamer. Allgemeine Fehlersuche für den Daemon und
das Synchronisieren steht in [`operation.de.md`](operation.de.md).

### Den Hub pausieren

Der Hub lässt sich wie jedes Gerät pausieren, aber nur auf seiner eigenen
Kommandozeile (`ssh <hub>`, dann `blackup pause [--for 1h]` und
`blackup resume`); kein Client kann das. Was das allgemein heisst:
[`operation.de.md`, Abschnitt 6](operation.de.md#6-pausieren). Für einen Hub:

- die Clients sehen ihn als offline, und über ihn wird nichts weitergereicht;
- **es wird nicht gesichert**, bis er fortsetzt;
- Versionen, Wiederherstellen und Alarme über den Hub gehen weiter;
- nach 24 Stunden geht der Alarm an die Kanäle des Hubs, und Clients, die diesen
  Hub fragen, zeigen ihn ebenfalls. Nur Fortsetzen auf dem Hub beendet ihn;
- dasselbe gilt für den Alarm, wenn Syncthing 10 Minuten nach einer Pause nicht
  zurück ist.

## 7. Abbau

*Schritt für Schritt: [Den Hub pflegen](guide/look-after-the-hub.de.md)*

```bash
scripts/hub/remove.sh <hub>                                     # service, unit, binaries
scripts/hub/remove.sh <hub> --purge                             # additionally the data (asks)
scripts/hub/remove.sh blackup-test@<host> --instance test       # test instance, always with data
scripts/hub/remove.sh <hub> --purge --dry-run                   # only show

# as an admin: remove ufw rules (only with the comment blackup), linger and the user itself
scripts/hub/create-service-user.sh <admin>@<host> --instance test --remove --purge
```

Ohne `--purge` behält das Entfernen des Benutzers dessen Home (der Pfad wird
ausgegeben). Zum Schutz vor Tippfehlern werden nur Konten geändert oder
gelöscht, die `create-service-user.sh` selbst angelegt hat (Marker, UID,
Home).

`--purge` (prod) löscht `~/blackup` **nicht** pauschal, sondern nur:

- die Pool-Ordner, die diese Instanz kennt, ermittelt **vor** dem Stoppen des
  Dienstes über `blackup pool list --json` und zusätzlich aus
  `~/.local/state/blackup/state.json` (so funktioniert es auch, wenn der
  Daemon nicht läuft); jeder Pfad wird mit `realpath` aufgelöst (ein
  symbolischer Link im Pfad führt nicht aus `$HOME` hinaus) und direkt vor dem
  Löschen auf dem Hub nochmals geprüft; nur Pfade unterhalb des echten `$HOME`
  werden gelöscht, alles andere wird gemeldet und bleibt; Ordner ausserhalb von
  `default_pool_dir` (mit `--path` beigetreten) sind in der Liste markiert,
- `~/.config/blackup` und `~/.local/state/blackup`,
- `~/blackup` selbst nur, wenn es danach leer ist.

Die Pfade sind auf die Standardorte festgelegt, die `setup.sh` einrichtet
(`XDG_CONFIG_HOME`/`XDG_STATE_HOME` werden bewusst ignoriert). `remove.sh`
ändert keine ufw-Regeln: `create-service-user.sh --remove` löscht sie, und nur
die mit dem Kommentar `blackup` (andere Regeln bleiben und werden gemeldet;
auch wenn der Benutzer schon weg ist). Es wartet bis zu 20 s, bis alle
Prozesse des Benutzers beendet sind, bevor es `userdel` aufruft.

Die Liste wird vor dem Löschen gezeigt und muss mit `yes` bestätigt werden.
Können weder der Daemon noch `state.json` die Pools nennen, bricht das Skript
ab, ohne etwas zu ändern. `--instance test` löscht immer genau
`~/.blackup-test-home` und `~/blackup-test`. Linger bleibt mit `remove.sh`
unverändert; `create-service-user.sh --remove` schaltet ihn zusammen mit dem
Benutzer ab.

## 8. Sicherung und Wiederherstellen

Der Hub sichert die Pools, in denen er Mitglied ist, mit borg auf eine Hetzner
Storage Box. Clients fragen ihn per SSH nach Versionen und holen
Wiederherstellungen von ihm. Dieser Abschnitt beschreibt die Einrichtung; wie
Sicherungen laufen, die Alarme und die Rezepte zum Wiederherstellen stehen in
[`backup.de.md`](backup.de.md).

**Ziel:** ein Sub-Account einer Storage Box, darin der Unterordner `blackup/`
(Testinstanz: `blackup-test/`). Andere Daten im Sub-Account bleiben unberührt. Der Hub bekommt einen **eigenen** Schlüssel
(`~/.ssh/blackup_storagebox`); er wird an die `authorized_keys` des
Sub-Accounts **angehängt**, und alle anderen Schlüssel bleiben. Kontonamen
stehen nirgends im Repository; sie kommen nur als Parameter.

### 8.1 Auf dem Hub einrichten

*Schritt für Schritt: [Backups einschalten](guide/turn-on-backups.de.md)*

Voraussetzung: Die Instanz läuft (`setup.sh`, Abschnitt 2). Dann auf deiner
Maschine im Repository:

```bash
# production instance
scripts/hub/backup-setup.sh <hub> --storagebox uNNNNNN-subN --subdir <base-directory>
# test instance
scripts/hub/backup-setup.sh blackup-test@<host> --instance test \
  --storagebox uNNNNNN-subN --subdir <base-directory>
# only show what would happen (downloads borg and checks the sum, changes nothing)
scripts/hub/backup-setup.sh blackup-test@<host> --instance test \
  --storagebox u000000-sub0 --subdir example-backup --dry-run
```

**In einem echten Terminal ausführen:** `backup-setup.sh` fragt interaktiv
(Bestätigung der Host-Schlüssel der Box, Passwort des Hauptaccounts). Über
nicht interaktive Wrapper (z. B. ein Wrapper-Skript, CI) hängt es oder
scheitert.

`--storagebox` ist der Sub-Account (Muster `uNNNNNN-subN`), `--subdir` sein
Basisverzeichnis im Hauptaccount (nur Buchstaben, Ziffern, `.`, `_`, `-`, nicht
mit `.` oder `-` beginnend). Das Skript leitet den Hauptaccount (`uNNNNNN`) ab;
beide Hosts heissen `<name>.your-storagebox.de`, SSH auf Port 23. Das Skript
braucht kein sudo und ist wiederholbar (was schon passt, bleibt):

1. **borg 1.4.5** (Standalone-Binary `borg-linux-glibc231-x86_64`) wird auf
   deiner Maschine heruntergeladen (Cache `~/.cache/blackup-hub`), gegen die
   festgenagelte SHA256-Summe geprüft (bei Abweichung gelöscht und
   abgebrochen) und nach `~/.local/bin/borg` des Dienstbenutzers kopiert (nur,
   wenn dort ein anderes liegt). Auf dem Hub muss `borg --version` genau
   `borg 1.4.5` sagen. Das apt-Paket von Ubuntu wird nicht benutzt.
2. `borg_path` in der `config.json` der Instanz wird auf diesen Pfad gesetzt
   (andere Schlüssel bleiben); der Dienst startet nur neu, wenn sich der Wert
   ändert. Schlägt dieser Neustart fehl, wiederholt ihn der nächste Lauf
   (Marker `.borg-path-restart-pending` neben `config.json`).
3. Der Hub-Schlüssel `~/.ssh/blackup_storagebox` (ed25519, keine Passphrase,
   Kommentar `<service-user>@<Hostname des Hubs>`) wird angelegt, falls er
   fehlt.
4. **Host-Schlüssel:** Der Hub scannt den Host des Sub-Accounts und den Host
   des Hauptaccounts; beide müssen dieselben Schlüssel zeigen. Das Skript zeigt
   die Fingerabdrücke und fragt: "Do these match the fingerprints Hetzner
   publishes? [y/N]". Mit den in Hetzners Dokumentation veröffentlichten
   vergleichen (Storage Box, SSH-Host-Schlüssel). Nur bei `y` werden genau die
   gezeigten Schlüssel in die `known_hosts` des Hubs eingetragen (für beide
   Namen). Ein Abbruch der Eingabe (Ctrl-D) zählt als "nein". Stehen genau
   diese Schlüssel schon in `known_hosts`, entfällt die Frage.
5. **Den Schlüssel über den Hauptaccount hinzufügen** (`install-ssh-key`
   existiert bei dieser Box-Generation nicht): Der Hub öffnet eine
   SSH-Master-Verbindung zum Hauptaccount. ssh fragt **einmal nach dem
   Passwort des Hauptaccounts** (interaktiv, `ssh -t`); es geht nur an ssh und
   wird nie gespeichert oder protokolliert; ein falsches Passwort endet mit
   "login to the main account … failed", ohne etwas zu ändern. Über diese
   Verbindung prüft es zuerst, dass das Basisverzeichnis `<subdir>` existiert
   (sonst Abbruch: Ein Tippfehler in `--subdir` legt nichts an), liest dann
   `<subdir>/.ssh/authorized_keys` (fehlt sie, beginnt es mit einer leeren
   Datei; **bei jedem anderen Fehler bricht es ab, ohne zu schreiben**), hängt
   den Hub-Schlüssel nur an, wenn er fehlt, lädt die Datei als
   `authorized_keys.blackup-new` hoch und legt sie mit `mv` an ihren Platz
   (nie eine halbe Datei), setzt dann `.ssh` auf 700 und die Datei auf 600. Am
   Ende wird die Master-Verbindung geschlossen.
6. **Login-Test** als Sub-Account mit dem Hub-Schlüssel (`ls`, BatchMode).
   Dieser Test läuft auch vor Schritt 4: Funktioniert der Login schon
   (Wiederholung, z. B. bei einem borg-Update), entfallen die Schritte 4 und 5
   ganz: keine Frage, kein Passwort des Hauptaccounts.
7. `blackup backup init --target
   ssh://<sub-account>@<sub-account>.your-storagebox.de:23/./blackup[-test]
   --ssh-key ~/.ssh/blackup_storagebox` (`remote_path` bleibt beim Standard
   `borg-1.4`). Die **Passphrase erscheint nur hier im Terminal**: sofort in
   den Passwortmanager legen. Ist die Sicherung schon eingerichtet, entfällt
   `init` und das bestehende Ziel wird angezeigt; weicht es vom berechneten ab
   (falsches `--storagebox` oder `--instance`?), warnt das Skript. Ein anderes
   Ziel wird nie stillschweigend übernommen.

Danach auf dem Hub die Pools einzeln hinzufügen:

```bash
blackup backup enable <pool>          # creates the repository, shows the paper key once
blackup backup status
```

Dann die Benachrichtigungskanäle (ntfy, Mail, Uptime Kuma) einrichten, jeden
einzeln einschalten und einen Test senden: Die Befehle stehen in
[`backup.de.md`](backup.de.md) Abschnitt 5.

**Was in den Passwortmanager gehört:** die Passphrase (einmal pro Hub, aus
`backup init`) und der Papierschlüssel **jedes Pools** (aus `backup enable`).
Ist der Hub verloren, kann ohne die Passphrase niemand eine Sicherung lesen; den
Paper-Key braucht es zusätzlich, wenn der Schlüssel im Repository beschädigt ist.

### 8.2 Clients für Wiederherstellungen berechtigen

*Schritt für Schritt: [Ein Gerät mit dem Hub verbinden](guide/connect-to-hub.de.md)*

Auf dem Client zuerst den Hub setzen; das erzeugt den Wiederherstellungs-Schlüssel
(`~/.ssh/blackup_restore`, mit `BLACKUP_HOME` darunter
`remote/id_ed25519`):

```bash
blackup backup remote set <hub>
```

Dann auf deiner Maschine im Repository, pro Client:

```bash
scripts/hub/allow-restore.sh <hub> --client <client>                       # client via ssh
scripts/hub/allow-restore.sh <hub> --client local                          # this machine
scripts/hub/allow-restore.sh blackup-test@<host> --instance test --client <client>
scripts/hub/allow-restore.sh <hub> --client <client> --dry-run
```

Das Skript fragt den Client (`blackup backup remote show --json`; `--instance`
gilt auch dort: test = `~/.blackup-test-home`) nach Geräte-ID und öffentlichem
Schlüssel, prüft beide streng (Syncthing-Geräte-ID, `ssh-ed25519`-Schlüssel; ein
Kommentar mit ungewöhnlichen Zeichen wird weggelassen) und trägt auf dem Hub in
`~/.ssh/authorized_keys` ein:

```
command="env XDG_RUNTIME_DIR=/run/user/<uid> [BLACKUP_HOME=…] <binary> remote-serve --device <id>",restrict ssh-ed25519 …
```

(`allow-restore.sh` behält das vorangestellte `XDG_RUNTIME_DIR`; es schadet
nicht, die CLI fände den Socket auch ohne.)

Mit diesem Schlüssel funktioniert auf dem Hub nur `remote-serve` (keine Shell,
kein Forwarding), und nur für Pools, in denen das Gerät laut Ledger Mitglied
ist. Was ein Gerät mit ihm verlangen kann:

| Operation | Was sie liefert |
|---|---|
| `versions` | die früheren Versionen eines Pfads |
| `catalogue` | die zusammengeführte Liste aller Sicherungen eines Pools und die Versionen, die der Hub aufbewahrt ([`backup.de.md`](backup.de.md#blättern-und-wiederherstellen-ohne-hub)) |
| `export` | die Dateien einer Version, als tar-Strom |
| `alarms`, `alarm-history`, `ack` | die Alarme, die das Gerät sehen darf, und deren Quittieren |
| `info` | die blackup-Version des Hubs |
| `backup-info`, `backup-set` | Zustand und Einstellungen der Sicherung (Abschnitt 8.6) |

Auf dem Hub laufen höchstens 3 Versionslisten, Kataloge oder Exporte gleichzeitig
(über alle Clients); weitere werden sofort mit "the hub is busy … try again in
a minute" abgewiesen (das Abfragen von Alarmen ist nicht begrenzt). Ein Export,
der auf den borg-Slot wartet (z. B. hinter einer laufenden Sicherung), belegt
keinen dieser Plätze. Eine alte Zeile desselben Geräts wird ersetzt, andere
Zeilen bleiben.

Der Client muss den Host-Schlüssel des Hubs bereits in `~/.ssh/known_hosts`
haben (blackup fragt nie, sonst "hub not reachable"); einmal von Hand:
`ssh -i ~/.ssh/blackup_restore -o IdentitiesOnly=yes -T <hub>`, den
Fingerabdruck bestätigen (die Fehlermeldung danach ist normal; siehe
[`backup.de.md`](backup.de.md) Abschnitt 6). Test auf dem Client:
`blackup pool versions <pool> <path>`.

Ein Client, den deine Maschine nicht direkt per ssh erreicht, braucht einen
ssh-Alias (z. B. mit `ProxyJump`). Ohne ssh-Zugang (z. B. ein Container) die
Zeile aus `blackup backup remote show` auf dem Client nehmen und von Hand auf
dem Hub eintragen, wobei `blackup` wie oben durch
`env XDG_RUNTIME_DIR=… [BLACKUP_HOME=…] <binary>` der Instanz ersetzt wird.

### 8.3 Wo was liegt

| | Ort |
|---|---|
| borg | `~/.local/bin/borg` des Dienstbenutzers (`borg_path` in `config.json`) |
| Hub-Schlüssel für die Storage Box | `~/.ssh/blackup_storagebox` (+ `.pub`) |
| Backup-Einstellungen, Passphrase, Status, Index, Katalog | prod `~/.local/state/blackup/backup/`, test `~/.blackup-test-home/backup/` |
| Schalter und Grenzen der Remote-Einstellungen | `backup/remote-settings.json` in diesem Ordner (Abschnitt 8.6) |
| Benachrichtigungen, Alarm-Log | prod `~/.local/state/blackup/notify/`, test `~/.blackup-test-home/notify/` |
| Repositories | Storage Box, `<subdir>/blackup/<pool-id>` oder `<subdir>/blackup-test/<pool-id>` |
| Client-Berechtigungen | `~/.ssh/authorized_keys` des Dienstbenutzers (Zeilen mit `remote-serve`) |

### 8.4 Zugriff entziehen

*Schritt für Schritt: [Den Hub pflegen](guide/look-after-the-hub.de.md)*

- **Einen Client aussperren:** `scripts/hub/allow-restore.sh <hub> --client
  <client> --remove` (entfernt nur die Zeile dieses Geräts). Ist der Client
  nicht mehr erreichbar: auf dem Hub die Zeile mit `--device <device-id>` aus
  `~/.ssh/authorized_keys` löschen. Wer aus dem Pool entfernt wird, verliert
  den Zugriff ohnehin. Ein ausgesperrter Client behält seine Kopie der Liste,
  samt den Namen gelöschter Dateien, und kann sie weiter durchsehen; die Kopie
  verschwindet, wenn sich seine Hub-Einstellung ändert oder das Gerät den Pool
  verlässt.
- **Den Hub-Schlüssel auf der Box zurückziehen:** über den Hauptaccount
  (`sftp -P 23 uNNNNNN@uNNNNNN.your-storagebox.de`, Passwort des Hauptaccounts)
  `<subdir>/.ssh/authorized_keys` herunterladen, die Zeile mit dem Kommentar
  `blackup@<hostname>` oder `blackup-test@<hostname>` löschen und die Datei
  wieder hochladen. Die anderen Zeilen bleiben unverändert.

### 8.5 borg-Update

Bewusst per PR, wie bei Syncthing: `BORG_VERSION`, `BORG_NAME` und
`BORG_SHA256` in `scripts/hub/lib.sh` ändern. Die Summe erst übernehmen,
nachdem die GPG-Signatur des Release-Binaries geprüft wurde (`<binary>.asc`
aus dem GitHub-Release, Schlüssel von Thomas Waldmann
`6D5B EF9A DD20 7580 5747 B70F 9F88 FB52 FAF7 B393`, `gpg --verify`; nur bei
"Good signature"). Dann `backup-setup.sh` erneut ausführen; es kopiert das neue
Binary (der Dienst muss dafür nicht neu starten). Weil der Hub-Schlüssel dann
schon funktioniert, fragt es weder nach dem Host-Schlüssel noch nach dem
Passwort des Hauptaccounts. `remote_path` auf der Box (`borg-1.4`) passt zu
allen 1.4.x.

### 8.6 Mitgliedern erlauben, Backup-Einstellungen zu ändern

*Schritt für Schritt: [Wann Backups laufen und wie lange sie bleiben](guide/backup-schedule.de.md)*

Standardmässig ändert nur der Hub seine eigenen Backup-Einstellungen. Der Admin
kann den Mitgliedern eines Pools erlauben, die Backup-Einstellungen dieses
Pools (Zeitverhalten, Aufbewahrung, Schwund-Schutz) innerhalb von Grenzen von
ihren eigenen Geräten aus zu ändern, in der GUI ("Hub und Backup") oder mit
`blackup backup set <pool> --via-hub …`. Der Schalter ist standardmässig
**aus** (`deny`) und existiert nur in einer SSH-Shell auf dem Hub; kein Client
und keine `remote-serve`-Operation kann ihn erreichen.

```bash
blackup backup remote-settings status       # on the hub: switch and limits
blackup backup remote-settings allow        # on, with the default limits
blackup backup remote-settings allow --min-keep-daily 14 --max-quiet 30m   # on, with your own limits
blackup backup remote-settings deny         # off (the default)
```

`allow` speichert die Grenzen in `backup/remote-settings.json` (ein erneuter
Aufruf ersetzt sie) und weist ein `--max-quiet` unter 60 s oder ein
`--max-max-interval` unter 1 h ab, die festen unteren Grenzen für Mitglieder;
`deny` wirkt ab der nächsten Anfrage. Jede akzeptierte
Änderung wird über die Benachrichtigungskanäle des Hubs gemeldet. Die Grenzen
und ihre Standardwerte, die Regeln, die jede Änderung bestehen muss, was
Mitglieder sehen, das Abschalten und die Fehlermeldungen stehen in
[`backup.de.md`](backup.de.md) Abschnitt 4.1.

## 9. Grenzen

*Schritt für Schritt: [Grenzen](guide/limits.de.md)*

- **Volle Platte:** Syncthing hält an (`minDiskFree`), ohne zu löschen;
  `blackup notify` meldet knappen Platz (`disk_min_free`, Standard 10 %).
- **Syncthing-Version festgenagelt (v2.1.3), borg festgenagelt (1.4.5):** kein
  Auto-Update, Sicherheitsupdates nur per PR (Abschnitte 5 und 8.5).
- **Eine Firewall des Anbieters** wird nur erkannt (Warnung), nicht geändert.
- **`create-service-user.sh` braucht einmal Admin-Rechte** und fasst nur eigene
  Konten an: `--user` muss `blackup` oder `blackup-<suffix>` heissen, ein
  bestehendes Konto nur mit dem Marker `blackup service user` im GECOS-Feld,
  UID ≥ 1000 und Home `/home/<name>` (sonst Abbruch, unabhängig von Gruppen).
  Ein Konto in `sudo`, `admin`, `wheel`, `docker`, `lxd`, `disk` oder `root`
  wird abgelehnt und nie stillschweigend geändert. Das Passwort ist gesperrt
  und wird bei jedem Lauf geprüft, Linger über
  `/var/lib/systemd/linger/<name>` bestätigt. Es richtet `~/.ssh` und
  `authorized_keys` **als Dienstbenutzer** ein (`sudo -u <name> -H`), nie als
  root, weil root einem dort abgelegten Symlink folgen würde (z. B. nach
  `/etc/passwd`). Ist `~/.ssh` oder `authorized_keys` ein Symlink, bricht es
  ab. Ein nach `--remove` ohne `--purge` behaltenes Home wird übernommen, wenn
  der Benutzer neu angelegt wird (`chown -R`).
- **UID-Kollision mit Containern** (`useradd` kann dem
  Dienstbenutzer eine UID geben, etwa 1001, unter der auf derselben Maschine schon
  Container laufen; beide könnten dann gegenseitig auf Dateien und Prozesse zugreifen):
  Neue Dienstbenutzer bekommen daher eine ID ab 2000, die auch kein laufender
  Prozess nutzt (siehe Abschnitt 2). Läuft bei einem wiederholten Aufruf ein
  Prozess mit der UID oder GID eines bestehenden Dienstbenutzers ausserhalb
  seiner eigenen Sitzung (cgroup nicht unter `user-<uid>.slice`, z. B.
  `docker-…scope`), bricht das Skript mit "UID/GID collision" ab: den Benutzer
  mit `--remove` entfernen und neu anlegen. Ist der genannte Prozess kein
  Container, sondern z. B. ein Cron-Job des Dienstbenutzers oder ein
  übriggebliebenes `sudo -u` in einer Admin-Sitzung, stattdessen diesen Prozess
  beenden (die Meldung sagt das ebenfalls). `--remove` wartet nur auf die
  eigenen Prozesse des Benutzers, nennt fremde mit derselben ID und lässt sie
  laufen (es beendet nie Prozesse). IDs, die nur in Dateien gestoppter
  Container existieren, werden nicht erkannt.
- **Veraltete feste Adresse:** Discovery und Relays funktionieren weiterhin,
  nur die direkte Verbindung scheitert, bis `setup.sh` (oder `blackup device
  addresses set …`) die Adresse korrigiert.
- **Restfenster beim Purge (TOCTOU):** Zwischen der `realpath`-Prüfung auf dem
  Hub und dem `rm -rf` bleibt ein winziges Zeitfenster, in dem ein Prozess
  desselben Benutzers eine Pfadkomponente gegen einen Symlink tauschen könnte;
  akzeptiert (das kann nur der eigene Benutzer, und der Dienst ist schon
  gestoppt).
- **ufw-Regeln gehören blackup nur über den Kommentar:**
  `create-service-user.sh` legt eine Regel nur an, wenn für Port/Protokoll
  keine existiert, und `--remove` löscht nur Regeln mit dem Kommentar
  `blackup`; wer von Hand eine Regel mit diesem Kommentar anlegt, verliert sie
  beim Abbau.
- **Abwägung der Remote-Backup-Einstellungen:** Auch mit den unteren Grenzen
  kann ein Mitglied die Aufbewahrung bis auf die Grenze senken, sobald der
  Admin `allow` gesetzt hat (Abschnitt 8.6). Der Standard `deny` und der
  Hinweis bei jeder Änderung wirken dem entgegen; die Grenzen sollten so
  gewählt werden, dass die niedrigsten erlaubten Werte noch akzeptabel sind.
- Automatisierte Tests (laufen mit `make test`): die Hilfsfunktionen in
  `scripts/hub/lib.sh` (UID-Wahl, Prozessklassifizierung, Schlüsselwahl:
  `scripts/hub/lib_test.sh`) und der Ablauf von `create-service-user.sh` gegen
  Fakes für ssh, sudo, useradd & Co. und ein Fake-`/proc`
  (`scripts/hub/create-service-user_test.sh`); die übrigen Skripte: Abnahme
  durch `shellcheck` (`make lint`), `--dry-run` und E2E.
