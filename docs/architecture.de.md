# blackup-Architektur

> **Hinweis:** Dies ist die deutsche Übersetzung von [architecture.md](architecture.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

Diese Seite beschreibt, wie blackup gebaut ist, so wie es in v0.8.0
umgesetzt ist (Phasen 1 bis 4: Sync-Kern und CLI, Hub, Sicherung, GUI). Sie
ist die lesbare Zusammenfassung mit Diagrammen. Werkzeuge,
Make-Targets, Tests und der Release-Ablauf:
[`development.de.md`](development.de.md).

## 1. Überblick

blackup besteht aus einem Binary pro Rechner. Die CLI ist ein einfacher
Client: Sie spricht über einen lokalen Unix-Socket mit dem `blackup daemon`.
Die GUI (Phase 4, §11) ist ein zweiter Client desselben Sockets. Der Daemon
führt Buch über alle Pools dieses Rechners (Ledger + lokaler Store),
entscheidet mit dem Beitrittswächter über beitretende Geräte und berechnet
laufend den Sollzustand seiner **eigenen, separaten Syncthing-Instanz**, die
er als Kindprozess startet und über deren REST-API auf einem privaten
Unix-Socket (§6) er sie steuert.
Syncthing erledigt die eigentliche Datenübertragung zu anderen Rechnern (TLS,
P2P, Discovery, Relay-Fallback); blackup selbst überträgt keine Nutzdaten.

**Ort des Sockets.** Der Daemon lauscht auf `blackup.sock` in
`$XDG_RUNTIME_DIR` (wenn absolut und ein echter Ordner der eigenen UID ohne
Rechte für Gruppe und andere), sonst in `/run/user/<uid>` (gleiche Prüfung),
sonst im Zustandsordner; mit `BLACKUP_HOME` immer `$BLACKUP_HOME/blackup.sock`. Die
Regel gibt es zweimal mit gespiegelten Tests: `internal/config` (`socket.go`)
für Daemon und CLI, `gui/src-tauri/src/platform.rs` für die GUI. Clients
probieren der Reihe nach den Socket der Regel, `/run/user/<uid>/blackup.sock`
und den Socket im Zustandsordner und nehmen den ersten, der ein Socket der
eigenen UID ist und eine Verbindung annimmt (andere werden ohne
Verbindungsversuch übersprungen; antwortet keiner, gilt der erste, für die
übliche Fehlermeldung, aber nur, wenn er fehlt oder ein eigener Socket ist,
sonst ein Fehler ohne Verbindungsversuch). Die GUI entscheidet das pro Verbindung (Anfragen und
jeder Neuaufbau des Watch-Streams), daher findet sie einen Daemon wieder, der
am anderen Ort neu gestartet wurde. Der Daemon selbst probiert keine
Ausweichorte: `daemon.lock` verhindert schon einen zweiten Daemon.

![Architektur](diagrams/architecture.png)

## 2. Pakete

| Paket | Verantwortung |
|---|---|
| `internal/invite` | Einladungscode kodieren/dekodieren, HMAC-Beweis, Beitritts- und Entfernungshinweis-Labels |
| `internal/ledger` | Ereignisprotokolle lesen/schreiben (nur anhängen), zu `PoolState` zusammenführen; reine Logik |
| `internal/pathguard` | Pfade normalisieren, verschachtelte, doppelte oder gefährliche Pool-Pfade abweisen |
| `internal/store` | lokaler Pool-Zustand (`joining`/`member`/`rejected`/`leaving`/`removed`), atomar gespeichert |
| `internal/config` | Daemon-Konfiguration, XDG-Pfade, Test-Stellschrauben |
| `internal/model` | gemeinsame DTOs (Pool-Übersicht, Status) und typisierte Fehler (`usage`, `not_found`, `conflict`, `internal`) für pool, api, cli |
| `internal/peeraddr` | feste Geräteadressen prüfen und normalisieren (`Validate`, `Normalize`); genutzt von `ledger`, `config`, `pool` und `cli` |
| `internal/history` | lokaler Änderungsverlauf pro Pool (`<state>/history/<pool-id>.jsonl`), Kürzen nach Alter/Anzahl, Lückenmarker |
| `internal/stats` | Transferstatistik pro Gerät und "zuletzt vollständig synchron" pro Mitglied, eine lokale `stats.json` |
| `internal/syncthing` | REST-Client (Interface + HTTP-Implementierung), Prozess-Supervisor für den Syncthing-Kindprozess |
| `internal/pool` | Anwendungsfälle (create/join/leave/remove/close/open/ignores), Beitrittswächter, Sollzustand (`Desire`) und Reconciler; alles verdrahtet in `Manager.Tick` |
| `internal/aside` | ignorierte Dateien aufbewahren, die einer Löschung im Weg waren: in einen Satz in `.stversions` verschieben, Sätze auflisten und löschen ([§7](#ignorierte-dateien-im-weg-einer-löschung)) |
| `internal/realdir` | Ordner unter einem `os.Root` einzeln öffnen, durch keinen Link und über keinen Mount |
| `internal/daemon` | verdrahtet Config, Syncthing, `pool.Manager` und die lokale API, Event-/Reconcile-Schleife, sauberes Herunterfahren |
| `internal/api` | Unix-Socket-Server und typisierter Client (HTTP/JSON), `GET /v1/watch` (SSE) |
| `internal/watch` | Änderungs-Broadcaster für die GUI: Zusammenfassung, Fingerabdrücke pro Thema, Revisionszähler, Abonnenten (§11) |
| `internal/cli` | Befehle (cobra), Text-/`--json`-Ausgabe |
| `internal/conflict` | Konfliktkopien: auflisten, vergleichen, auflösen |
| `internal/gitconf` | die zwei Git-Einstellungen lesen und setzen, die synchronisierte Repositorys brauchen |
| `internal/update` | neue Releases suchen, installierte Dateien ersetzen, Daemon neu starten oder zurückgehen (§12) |
| `internal/pause` | ob dieses Gerät pausiert ist und bis wann, gespeichert in `pause.json` (§13) |
| `internal/fsutil` | Dateisystem-Helfer, darunter atomares Schreiben (Temp-Datei, fsync, rename) |
| `internal/version` | Build-Version |
| `internal/testnet` | nur für Tests: steuerbarer TCP-Proxy für Integrationstests |
| `cmd/blackup` | `main` |
| `tygo.yaml` | Generator-Konfiguration Go-DTOs → TypeScript (`gui/src/lib/gen/model.ts`, §11) |
| `gui/` | die GUI: Tauri-2-Hülle (`gui/src-tauri`, Rust) und Svelte-5-Oberfläche (`gui/src`, TypeScript); siehe [`gui.de.md`](gui.de.md) und §11 |

Phase 3 fügt `internal/borg`, `internal/backup`, `internal/notify`,
`internal/versions`, `internal/remote` und `internal/capped` hinzu (§10); v0.8
ergänzt `internal/catalogue`.

`pool` hängt nur vom Syncthing-**Interface** ab; Reconciler, Beitrittswächter
und Anwendungsfälle lassen sich daher mit einem Fake ohne echtes Syncthing
unit-testen.

## 3. Ein Pool sind zwei Syncthing-Ordner, das Ledger liegt im Steuerordner

Jeder Pool entspricht in Syncthing einem Datenordner (`bk-<pool-id>`, Pfad =
der vom Benutzer gewählte Ordner) und einem Steuerordner (`bk-<pool-id>-ctl`,
Pfad unter `~/.local/state/blackup/pools/<pool-id>/`). Im Steuerordner
schreibt jedes Gerät ausschliesslich in seine eigene Datei
`log/<device-id>.jsonl` (nur anhängen, fsync), sodass es nie Schreibkonflikte
gibt. Der Pool-Zustand (Mitglieder, offen/geschlossen, Geheimnis,
Ausschlussliste) ergibt sich aus der deterministischen Zusammenführung aller
Logs in totaler Ordnung (Lamport-Uhr, Geräte-ID, Sequenznummer).

Der Steuerordner nimmt keine Löschungen anderer Geräte an (Syncthing
`ignoreDelete`): Logs werden nie legitim gelöscht, und ein lokal gelöschtes
`log/` (Aufräumwerkzeug, Benutzer) darf nicht die Logs aller Mitglieder
löschen. Ein neu angelegtes `log/` und neue Log-Dateien werden zusammen mit
ihrem Verzeichniseintrag per fsync gesichert.

![Ledger](diagrams/ledger.png)

Zum Umgang mit fehlerhaften Zeilen beim Lesen eines Logs
(`internal/ledger/log.go`): Ein doppelter oder sinkender `seq`-Wert wird
verworfen (er kann nichts bereits Akzeptiertes mehr überschreiben); eine
**Lücke** in der Sequenz wird dagegen **akzeptiert**, nicht verworfen, weil
sonst jede spätere, gültige Zeile desselben Geräts für immer hinter der
verlorenen Zeile hängen bliebe. Beide Fälle werden mit `slog.Warn`
protokolliert. Eine Zeile über 1 MiB wird übersprungen (Schutz vor
kaputten oder riesigen Zeilen). Weitere Schutzregeln, jeweils mit Warnung:

- Zeilen mit `seq` oder `lamport` über 2^40 (`ledger.MaxSeq`/`MaxLamport`)
  zählen nicht; `Append` liefert an der Grenze einen Fehler
  (`ledger.ErrLogLimit`), statt überzulaufen.
- Pro Gerät muss der Lamport-Wert mit `seq` streng steigen; eine Zeile
  darunter wird verworfen (nur eine Konsistenzprüfung innerhalb einer
  Dateiversion, kein Schutz gegen ein Gerät, das sein Log neu schreibt;
  siehe §6).
- Pro Log-Datei werden höchstens 16 MiB gelesen, der Rest wird ignoriert;
  `Append` weigert sich, sobald das eigene Log nahe an dieser Grenze ist
  (`ledger.ErrLogLimit`), und schreibt nie eine Zeile über 1 MiB
  (`ledger.ErrLineTooLong`, z. B. "ignore list too large").
- Ist eine Grenze erreicht, scheitern alle Aktionen ausser `leave` mit einem
  Hinweis auf `leave`; `leave` vergisst den Pool ohne `left` (Warnung,
  Hinweis an den Benutzer), danach lässt sich auf demselben Ordner ein neuer
  Pool erstellen.

## 4. Der Beitritt als Ablauf

![Beitritt](diagrams/join-flow.png)

Ein beitretendes Gerät legt zunächst nur den Steuerordner und das
Beitrittsangebot an; den Datenordner erst, wenn das Ledger es als Mitglied
führt (damit die Ausschlüsse ab dem ersten Scan gelten). Ein Mitglied, zu dem
sich ein unbekanntes Gerät verbindet, registriert es zunächst vorläufig,
**ohne** einen Ordner zu teilen, und prüft sein Beitrittsangebot (Label
`blackup-join:v1:<proof>`, HMAC über Geheimnis, Pool-ID und die ID des
beitretenden Geräts) gegen das aktuelle Pool-Geheimnis. Ist der Pool offen
und der Beweis gültig, schreibt es `joined` in sein eigenes Log; die anderen
Mitglieder übernehmen das automatisch aus dem zusammengeführten Ledger.

**Das eigene Log nie neu beginnen:** Eine neu angelegte eigene Log-Datei gilt
für Syncthing als neuere Version der alten und würde die vollständige Kopie
auf allen Mitgliedern **ersetzen** (eine Änderung, keine Löschung, `ignoreDelete`
hilft also nicht). Daher:

- **Eigene-seq-Marke:** Der Store merkt sich pro Pool das höchste eigene
  `seq` (`store.Pool.OwnSeq`, aktualisiert nach jedem eigenen Anhängen und
  beim Lesen des eigenen Logs). Liegt das nächste `seq` nicht darüber (eigenes
  Log gelöscht oder abgeschnitten), verweigert `Append` für jeden
  Ereignistyp. `status`, `pool list` und `pool show` zeigen das als Fehler;
  `leave` vergisst einen solchen Pool ohne `left` zu schreiben. Abhilfe: die
  Datei `pools/<id>/log/<device>.jsonl` von dem Mitglied kopieren, dessen
  Kopie am vollständigsten ist (höchstes `seq` in der letzten Zeile,
  mindestens die oben genannte Marke), oder austreten. Keine Kopie verwenden,
  die darunter endet, und kein älteres Backup: Es würde die vollständigere
  Kopie auf allen Mitgliedern überschreiben.
- **Sperre ohne eigenes Log:** Ein Gerät ohne lokal vorhandenes eigenes Log
  (z. B. nach erneutem Beitritt, wo der Steuerordner leer beginnt) darf erst
  anhängen, wenn der Steuerordner mit einem verbundenen Mitglied synchron ist
  (`FolderStatus` "idle", nichts ausstehend und mindestens ein Mitglied
  verbunden); bis dahin ist ein altes eigenes Log aus einer früheren
  Mitgliedschaft angekommen.

`left` ist nur von der Sperre ausgenommen, nicht von der Marke: Austreten
muss immer funktionieren. Der Steuerordner bleibt beim Austreten geteilt, bis
ein Mitglied das `left` hat, daher würde eine `left`-Zeile mit `seq` 1 ein
altes Log auf allen Mitgliedern ersetzen. Restrisiko nur direkt nach erneutem
Beitritt, solange das alte eigene Log noch nicht angekommen ist. `created` ist
ausgenommen, weil ein neuer Pool ohne Vorgeschichte beginnt.

Zeitüberschreitungen: Nur ungültige Beitrittsangebote (falscher oder alter
Beweis, Pool geschlossen) führen dazu, dass das Gerät entfernt und für 10 min
gesperrt wird (`join_ban_s`); gar kein Angebot innerhalb von 60 s bedeutet,
dass das Gerät nur entfernt wird, ohne Sperre, und für eine kurze
Abkühlzeit nicht wieder aufgenommen wird (`min(join_probe_timeout_s,
join_ban_s)`). So kann ein Gerät, das gerade ausgetreten ist und das die
Mitglieder kurz als unbekanntes Gerät ohne Angebot sehen, sofort wieder
beitreten; die Abkühlzeit verhindert, dass zwei solche Geräte
sich endlos gegenseitig wieder aufnehmen. Gab es Kontakt zu einem Mitglied,
aber nach 120 s keine Aufnahme, wird der Status `rejected` mit einer
Erklärung in `pool show` (der Reconciler bietet den Beitritt weiter an, bis
ein Mitglied das Gerät aufnimmt oder der Benutzer `leave` ausführt).

## 5. Lebenszyklus eines Pools auf einem Gerät

![Lebenszyklus](diagrams/lifecycle.png)

Der Status liegt im lokalen Store (`internal/store`); `pool.Manager.Tick`
wertet die Übergänge bei jedem Durchlauf aus. Ein `removed`-Eintrag bleibt
sichtbar (ebenso die Dateien im Datenordner), bis der Benutzer `leave`
ausführt, was den Store-Eintrag löscht.

- **Vorläufig entfernt:** Wenn ein Gerät seine Entfernung nur aus dem
  Entfernungshinweis eines Mitglieds kennt (nicht aus seinem eigenen Ledger),
  ist `removed` vorläufig (`RemovedNotice` = Lamport der gemeldeten
  Entfernung): Der Datenordner geht, der Steuerordner bleibt. Zeigt das
  Ledger später, dass diese Entfernung gegen eine gleichzeitige verloren hat,
  wird das Gerät wieder `member`; führt das Ledger das Gerät nicht mehr, oder
  ist nach `removal_notice_s` (ab Beginn, `removed_notice_at` im Store)
  nichts dergleichen passiert, wird `removed` endgültig. `status` zeigt den
  Zustand als "removed (provisional)" mit einem Hinweis.
- **Unterbrochenes Austreten:** Steht das eigene `left` im Ledger, der Store
  aber noch `member` (Absturz zwischen den beiden Schritten), geht der Pool
  nach `leaving`, nicht nach `removed`, sofern das `left` nicht älter ist als
  der Beitritt (`JoinedAt`); ein älteres stammt aus einer früheren
  Mitgliedschaft und wird wie eine Entfernung behandelt.
- Ein zweites `leave` während `leaving` vergisst den Pool sofort.
- Beim Vergessen wird zuerst der `.stfolder`-Marker des Steuer-, Beitritts-
  und Hinweisordners gelöscht, dann der Rest.
- Der Daemon protokolliert jede Änderung an Syncthing auf Info-Ebene;
  angehaltene oder pausierte Pools und Pools, deren eigenes Log hinter der
  Marke liegt, werden einmal pro Problem beim Auftreten und beim Verschwinden
  protokolliert und in `status` und `pool list` (eine Zeile pro Pool unter der
  Tabelle) sowie in `pool show` als Fehler angezeigt; andere Probleme, die
  bei jedem Durchlauf wiederkehren (wartende Aufnahme, Pool, der sich nicht
  vergessen lässt), werden nur einmal protokolliert, danach auf Debug-Ebene.

## 6. Sicherheit

- Der Einladungscode enthält das Pool-Geheimnis im Klartext: Wer den Code
  hat, ist Schlüsselinhaber. Der Beweis (`HMAC-SHA256`) bindet den Beitritt an
  die ID des beitretenden Geräts: Ein abgefangener Beweis ist nutzlos, weil
  sich nur der Besitzer des Geräteschlüssels als dieses Gerät verbinden kann.
- Unbekannte Geräte werden 60 s lang auf Bewährung geduldet
  (`internal/pool/guard.go`). Nur ein Gerät mit ungültigem Beitrittsbeweis
  wird gesperrt (10 min); eines ohne Angebot wird nur entfernt und ruht kurz
  (Abkühlzeit). Höchstens 32 Kandidaten gleichzeitig; ein weiterer verdrängt
  den ältesten (Abkühlzeit, keine Sperre).
- `remove` schreibt `removed` **vor** `secret_rotated`: Entfernen sich zwei
  Mitglieder gegenseitig, während sie getrennt sind, gewinnt die Entfernung,
  die in der totalen Ordnung des Ledgers zuerst kommt; eine Geheimnis-Rotation
  des Verlierers zählt dann nicht mehr, weil er zu diesem Zeitpunkt kein
  Mitglied mehr ist. Die andere Reihenfolge liesse das Geheimnis des
  entfernten Geräts gewinnen.
- **Bekanntes Zeitfenster:** Nach `remove` kann das entfernte Gerät noch
  nachfolgende `secret_rotated`-Ereignisse empfangen (und damit theoretisch
  neue Geheimnisse sehen), bis die Reconciler **aller** verbleibenden
  Mitglieder seine Freigaben zurückgezogen haben; das passiert nicht
  zwingend auf allen Geräten gleichzeitig. Akzeptiertes Risiko; Abhilfe: den
  Pool nach einem `remove` mit `pool close` schliessen, bis alle Mitglieder
  aufgeholt haben.
- **Entfernungshinweis:** Ein entferntes Gerät verliert den Steuerordner
  sofort und würde sonst nie erfahren, dass es entfernt wurde. Verbleibende
  Mitglieder bieten ihm daher für `removal_notice_s` (Standard 7 Tage) einen
  leeren `sendonly`-Ordner `bk-<id>-removed` mit dem Label
  `blackup-removed:v1:<device>=<lamport>,…` an (Lamport der jeweiligen
  Entfernung). Ein wieder aufgenommenes Gerät (neues `joined` mit höherem
  Lamport als das alte `removed`) erkennt einen solchen inzwischen überholten
  Hinweis an seinem Label und weist ihn ab, statt sich fälschlich erneut auf
  `removed` zu setzen.
- Ein gleichzeitiges, konkurrierendes `joined(X)` mit höherem Lamport als ein
  `removed(X)` nimmt X deterministisch wieder auf (die totale Ordnung
  entscheidet, nicht die Ankunftsreihenfolge).
- **Grenzen des Ledgers:** Ereignisse sind nicht signiert, der Schreiber
  wählt die Lamport-Werte, und Syncthing prüft nicht, wer eine Datei
  schreibt. Die Obergrenze (§3) verhindert, dass eine einzelne Zeile mit
  riesigem Lamport alle Mitglieder stillschweigend ausser Kraft setzt. Der
  streng steigende Lamport pro Gerät verwirft nur widersprüchliche Zeilen
  innerhalb einer Dateiversion; ein Gerät kann sein Log jederzeit komplett
  neu schreiben. Restrisiken: Ein entferntes Gerät kann Ereignisse
  mit beliebigem Lamport einschleusen, solange irgendein Mitglied den
  Steuerordner mit ihm teilt (Abhilfe: den Pool schliessen und prüfen oder
  neu erstellen; die eigentliche Abhilfe wären signierte Ereignisse); ein
  Mitglied kann das weitere Anhängen mit einem Wert an der Obergrenze
  blockieren (laut, nicht still); die 16-MiB-Grenze gilt pro Datei, nicht für
  die Anzahl der Logs.
- `#include` in Ausschlussmustern anderer Mitglieder wird verworfen, auch
  hinter einem eingebetteten Zeilenumbruch (Muster werden zuerst in Zeilen
  zerlegt).
- **Daemon und Syncthing:** `daemon.lock` (`flock`) wird vor der
  Socket-Prüfung genommen, damit nie zwei Daemons dasselbe Home steuern. Jeder
  (Neu-)Start von Syncthing bekommt einen frischen API-Schlüssel; der Client
  fragt den Supervisor bei jeder Anfrage nach den Zugangsdaten. Die Geräte-ID
  der API wird beim Start gegen `syncthing device-id` (Zertifikat) geprüft
  und dann über den Antwort-Header `X-Syncthing-Id` festgenagelt, sodass ein
  fremder Prozess an Syncthings Stelle sofort auffällt. Nur
  steuerungsrelevante Ereignisse lösen sofort einen Reconcile aus (ausstehende
  Geräte/Ordner, Verbindungen, Ordnerfehler, Ereignisse der Steuer-/Beitritts-/
  Hinweisordner); Ereignisse der Datenordner warten auf den 30-s-Tick.
  `SIGTERM` während des Starts endet mit Exit-Code 0.
- Dateirechte: Steuer-/Zustandsordner `0700`, Store-/Config-/Ledger-Dateien
  `0600`, API-Socket `0600`. Syncthings eigene GUI/API läuft nur auf dem
  Unix-Socket `<syncthing-home>/gui.sock` (0600, im 0700-Home), nie auf TCP:
  Ohne GUI-Passwort würde Syncthing sonst jedem lokalen Benutzer mit nur dem
  CSRF-Token der Startseite Zugriff geben. Der API-Schlüssel wird dem
  Kindprozess über die Umgebungsvariable `STGUIAPIKEY` übergeben (nicht als
  Kommandozeilenargument, damit er nicht in der Prozessliste erscheint),
  zusammen mit `STMONITORED=yes` (Syncthing 2.1.3 läuft dann als ein
  einzelner Prozess, statt sich selbst zu forken) und `STNOUPGRADE=1`.

## 7. Datensicherheit

- Der Beitritt löscht nie etwas: Der Zielordner darf leer oder gefüllt sein;
  Syncthing gleicht ab: identische Dateien werden nicht übertragen, Dateien
  nur im Pool werden heruntergeladen, nur lokale Dateien hochgeladen,
  abweichende Dateien als Konflikt behandelt (die neuere unter dem
  ursprünglichen Namen, die ältere als `*.sync-conflict-<date>-<device>`
  behalten).
- Gelöschte/überschriebene Dateien landen standardmässig für 7 Tage
  (`staggered`, `maxAge=604800`; lokal pro Pool änderbar mit
  `blackup pool set <pool> --keep-versions <duration>|off`) in `.stversions`
  im Datenordner. Konfliktkopien werden nie gelöscht (`maxConflicts: -1`;
  Syncthings Standard wäre 10).
- Konfliktkopien werden nur auf Anfrage aufgelöst (API-Stufe 3):
  Der Anwender behält die aktuelle Datei oder die Kopie, nie beide unter
  einem Namen. Die verworfene Datei wird nach `.stversions` verschoben
  (nichts wird gelöscht oder überschrieben): eine verworfene Kopie unter
  ihrem eigenen Namen, eine ersetzte aktuelle Datei unter deren Namen.
  Mehrere Kopien derselben Datei bilden so nie eine gemeinsame
  Versionsreihe, die Syncthings gestaffeltes Aufräumen auf eine Version pro
  Intervall ausdünnen würde; sie laufen wie jede Version mit der
  Versionsaufbewahrung des Pools ab. Die Versionsliste einer Datei enthält
  ihre aufbewahrten Konfliktkopien, und eine davon kommt beim
  Wiederherstellen als Konfliktkopie zurück. Kopien von Syncthings eigenen
  Dateien (`.stignore`, `.stfolder`, `.stversions`, temporäre Dateien) werden
  weder aufgelistet noch aufgelöst, und Auflösungen im selben Pool laufen
  nacheinander. Pro Eintrag
  müssen Grösse und Änderungszeit beider Seiten dem entsprechen, was der
  Aufrufer gesehen hat, sonst wird er als `changed` übersprungen; ein
  Sammel-«Kopie übernehmen» überspringt Kopien, die dieselbe aktuelle Datei
  teilen (`ambiguous`); schlägt die zweite Umbenennung fehl, kommt die
  aktuelle Datei zurück. Jede aufgelöste Kopie landet in der lokalen
  Pool-Historie (Aktion `resolved`, nicht synchronisiert), und der
  Konfliktzähler wird sofort neu berechnet.
- Die Konfliktliste nennt das Gerät, von dem die gültige Version stammt, nur
  wenn das sicher ist (`pool.madeByWinner`). Syncthing schreibt die Kurz-ID
  des *Gewinners* in den Namen der Kopie; als Urheber gilt dieses Gerät nur,
  wenn es laut Syncthings eigenen Einträgen die Datei zuletzt geändert hat,
  und zwar vor dem Entstehen der Kopie, und die Datei auf der Platte dem
  Eintrag entspricht. Im Zweifel wird kein Gerät genannt. Der Daemon liefert
  auch die Anzahl Dateien (mehrere Kopien einer Datei zählen einmal), die
  Aufbewahrungsfrist, ob beide Seiten identisch sind und ob eine Datei zu
  einem Git-Repository gehört (Index oder übriges `.git`), sodass CLI und GUI
  dasselbe sagen.
- Eine vorhandene, abweichende `.stignore` im Beitrittsordner wird nach
  `<state>/ignore-backups/<pool-id>.stignore` gesichert (nicht im
  Pool-Ordner, damit sie nicht mitsynchronisiert wird), bevor blackup seine
  eigene schreibt.
- Pools mit unlesbarem Ledger oder Einladungscode werden **angehalten**
  (held): Ihre Syncthing-Ordner werden weder geändert noch gelöscht, bis sie
  wieder lesbar sind (`Manager.views`, `hold` in `Desired` gesetzt). So führt
  ein vorübergehend kaputter oder noch nicht synchronisierter Steuerordner nie
  zu Datenverlust in anderen Pools. Ein Pool im Zustand member, leaving oder
  vorläufig entfernt, dessen Ledger gar kein Log mehr enthält, wird ebenfalls
  angehalten.
- Pfadschutz (`internal/pathguard`): kein Pool in einem Pool, kein Pool um
  einen Pool, kein doppelter Pfad (auch über Symlinks aufgelöst), keine
  System- oder blackup-eigenen Ordner. Wird ein Konflikt erst zur Laufzeit
  sichtbar (z. B. ein nachträglich umgebogener Symlink), pausiert der
  Reconciler nur diesen einen Datenordner, statt ihn zu synchronisieren.
- Der `.stfolder`-Marker stoppt einen Ordner, dessen Platte verschwindet,
  sodass es keine Massenlöschung in anderen Pools gibt.

### Ignorierte Dateien im Weg einer Löschung

Ein Ordner wird auf einem anderen Gerät gelöscht, umbenannt oder verschoben,
und hier liegen Dateien darin, die der Pool ignoriert. Vielleicht gibt es
sie nur hier.

**Kein `(?d)`.** Vor einem Ignoriermuster erlaubt es Syncthing, solche Dateien
mit dem Ordner zu löschen. Bis v0.8.0 hatte es fast jede Zeile. Jetzt steht es in
`.stignore` nur noch vor 13 Wegwerfnamen (`node_modules`, `.cache` …; `throwaway`
in `internal/pool/ignorelist.go`), und nur, wenn die gespeicherte Zeile es hat;
eine Zeile, die ein Benutzer hinzufügt, wird ohne gespeichert. Die Liste im
Ledger wird nicht umgeschrieben: Es gibt nichts zu migrieren, ein aktualisiertes
Gerät ist geschützt, und ältere machen weiter wie bisher, löschen also
auch. CLI, API und GUI zeigen die Zeilen ohne `(?d)`, und beim Speichern behalten
die Zeilen, die noch da sind, ihre gespeicherte Form.

**Meldung, Verschieben, neuer Versuch** (`internal/pool/clearway.go`, am Ende
jedes `Manager.Tick`, ausserhalb seiner Sperre):

1. Ohne `(?d)` behält Syncthing den Ordner und meldet in `folder/errors`
   "contains ignored files". Die Meldung muss 5 s bestehen.
2. Der Inhalt des Ordners wird aufgelistet, der Ordner gescannt, die Fehler werden
   neu gelesen, und jeder Eintrag wird in Syncthings Datenbank nachgeschlagen.
   Verschoben wird nur, was ignoriert oder dort unbekannt ist, und nur, wenn es mit
   demselben Inode in der Liste stand: Auch eine Datei, die erst nach dem Scan
   geschrieben wurde, zum Beispiel von einer Wiederherstellung, ist unbekannt. Sie
   wartet auf den nächsten Scan. Eine geteilte Datei oder ein Eintrag mit eigenem
   Fehler bleibt, ebenso alles in einem Ordner, den Syncthing nicht lesen konnte.
   Ein zweiter Scan, von `.stfolder`, kostet nichts und zeigt, dass der erste nicht
   abgebrochen wurde: Das tut Syncthing ohne Fehler, wenn es den Ordner neu startet. Hat die Liste Ausnahmen (`!`), werden ignorierte Ordner
   Datei für Datei geräumt.
3. `internal/aside` verschiebt jeden Eintrag als Ganzes nach
   `.stversions/.blackup-ignored/<UTC-Zeit>/<alter Pfad>`: eine Umbenennung, die
   nichts ersetzt, die Grösse spielt also keine Rolle. Es folgt keinem Link und
   verschiebt nichts, worin etwas eingehängt ist. Geht es nicht, bleibt alles, der
   Pool zeigt den Grund, und nach 10 Minuten folgt ein neuer Versuch.
4. Syncthing löscht den Ordner bei seinem eigenen nächsten Versuch. Dessen
   Zeitgeber beginnt bei einer Minute und verdoppelt sich nach jedem Fehlschlag bis
   auf etwa eine Stunde. Ein Scan beschleunigt das nicht, darum verlangt
   blackup keinen.

Nichts geschieht, während das Gerät pausiert ist, nachdem der Pool verlassen
wurde oder ohne `.stfolder`.

**In `.stversions`**, weil es auf demselben Dateisystem liegt, nicht
synchronisiert wird und in keinem Backup ist. Syncthings stündliches Aufräumen
kommt auch dort vorbei und löscht Dateien, deren Pfad wie der einer Version
aussieht (`a~20261231-115229.txt`); diese erhalten die Endung `.kept`. Die
Versionslisten lassen den Ordner aus. `<state>/aside.json` hält fest, zu
welchen gelöschten Ordnern ein Satz gehört. Der Hinweis `ignored:<pool-id>`
betrifft den neuesten Satz. Ein späterer Satz löst einen neuen aus, ausser
Hinweise der letzten 24 Stunden haben seine Ordner schon genannt: Ein Programm,
das weiter in einen gelöschten Ordner schreibt, erzeugt alle paar Minuten einen
neuen Satz.

**Aufräumen.** Einmal pro Stunde werden Sätze gelöscht, die älter sind als die
Versionsaufbewahrung des Pools, oder als 7 Tage, wo diese 0 ist: Niemand hat
sich entschieden, diese Dateien zu löschen. Der älteste kommt zuerst dran, damit
der, um den es im Hinweis geht, am längsten bleibt. Dateien, die wie Versionen
aussehen, bleiben: Sie gehören zu einem Pool-Ordner namens `.blackup-ignored`, und
Syncthing löscht sie. Beim ersten Blick nach einem
Start wird nichts gelöscht.

**Die Uhr-Regel** (`strictClock`). Springt die Uhr eines Geräts vor, sähe jeder
Satz alt aus. Das Aufräumen liest sie darum nicht direkt: Es rechnet von seiner
eigenen letzten Zeit weiter, mit der Zeit seit dem Systemstart, die auch den
Standby zählt. Ist die Uhr des Geräts dem 24 Stunden lang voraus, rückt die
Zeit des Aufräumens um den kleinsten Vorsprung dieser Stunden vor. Sätze mit einem Datum in der
Zukunft bleiben. Die erste Zeit nach einem Start lässt sich mit nichts
vergleichen und wird geglaubt.

## 8. Tests

Die Tests sind in Ebenen aufgeteilt: Go-Unit-Tests ohne Syncthing (`pool`
hängt nur vom Syncthing-Interface ab, darum laufen Reconciler,
Beitrittswächter und Anwendungsfälle gegen einen Fake), Integrationstests mit
vollständigen Knoten und einem steuerbaren TCP-Proxy (`test/integration/`,
Szenarien H1–H9 für den Hub, B1–B11 für Sicherung und Wiederherstellung,
W1–W2 für den Watch-Stream, R1–R2 für Remote-Einstellungen), GUI-Unit-Tests
(vitest, `cargo test`), WebDriver-Tests gegen einen Debug-Build
(`make gui-e2e`), die Desktop-Ende-zu-Ende-Suite gegen das echte AppImage
(`make gui-desktop-e2e`) und manuelle Tests auf echten Rechnern.
Befehle, Voraussetzungen, CI und die Prüfungen vor einem Merge oder Release:
[`development.de.md`](development.de.md#4-testebenen).

<a id="9-hub-adressen-verlauf-und-statistik"></a>

## 9. Hub, Adressen, Verlauf und Statistik

Phase 2 fügt einen dauerhaft laufenden Knoten und drei Auswertungen hinzu, die für
**jedes** Gerät gelten, nicht nur für den Hub.

### Hub = gewöhnliches Mitglied

![Hub](diagrams/hub.png)

Im Code ist der Hub kein Sonderfall: Er ist ein Gerät, das dauerhaft läuft und
eine feste Adresse bekannt gibt. Zwei Geräte A und B, die nie gleichzeitig
online sind, synchronisieren trotzdem, weil sich beide zum Hub verbinden,
sobald sie online sind: A ändert → der Hub übernimmt es sofort → A geht offline
→ B kommt online → holt alles vom Hub (Store-and-Forward, kein Live-Weg
zwischen A und B nötig).

### Feste Adressen (`addresses_set`)

Jedes Gerät kann seine eigenen festen Adressen im Pool-Ledger bekannt geben
(`blackup device addresses set …`, Ereignistyp `addresses_set`, nur die
eigenen Adressen des Schreibers, das letzte Ereignis pro Gerät gewinnt). Für
jedes andere Gerät setzt der Reconciler:

- hat die lokale `config.json` `peer_addresses` für dieses Gerät, **nur
  diese**; sie **ersetzen** Ledger-Adressen und `dynamic` (keine Vereinigung;
  lokale Übersteuerung, z. B. für Tests mit einem Proxy);
- andernfalls die Vereinigung der Ledger-Adressen dieses Geräts aus allen
  Pools, in denen es Mitglied ist (sortiert, ohne Duplikate, höchstens 8),
  plus `dynamic`.

Discovery und Relays bleiben zusätzlich aktiv. So findet ein Client den Hub
auch ohne Discovery, sobald der Hub seine öffentliche Adresse gesetzt hat.

### Transport: QUIC vor TCP

Der Daemon setzt die Verbindungsprioritäten von Syncthing (kleiner gewinnt):
QUIC LAN 5, TCP LAN 10, QUIC WAN 15, TCP WAN 30, Upgrade-Schwelle 0 (Relay
bleibt bei Syncthings 50). TCP erkennt eine tote Verbindung in Syncthing erst
nach fest eingebauten 300 s + 150 s, ein Peer mit neuer IP (Netzwechsel,
Standby) blieb deshalb 5 bis 7,5 Minuten offline; QUIC erkennt das nach 30 s
und kann die Verbindung migrieren. Gemessen am 18.10.2026: Wiederverbindung
im Median 2 s (max. 99 s) mit QUIC gegenüber 280 bis 370 s mit TCP. Ist UDP
gesperrt, fällt Syncthing nach etwa 45 s auf TCP zurück (ein Kaltstart ohne
UDP verbindet per TCP in etwa 5 s). Kosten: etwa 10 % weniger Durchsatz und
mehr CPU pro Byte, akzeptiert. Werte in `internal/daemon/daemon.go`
(`SyncthingOptions`).

### Sync-Stand pro Mitglied

`pool show`/`status`/`pool list` zeigen für jedes andere Mitglied, ob es
online ist, wann es zuletzt gesehen wurde und ob es alles hat
(`completion`), aus Syncthings `Completion`-Abfrage gegen den **zuletzt
bekannten Index** dieses Mitglieds; für ein getrenntes Gerät beantwortet das
"hatte es alles, als es zuletzt online war?". Ein REST-Aufruf pro anderem
Mitglied und Pool, nur auf Nachfrage (nicht im 30-s-Tick); die Spalte
`UP-TO-DATE` (`status`/`pool list`) fasst das zusammen als "andere Mitglieder
mit `completion` = 100 / andere Mitglieder insgesamt". Alle diese
Anzeigeaufrufe eines Befehls teilen sich eine Frist von 5 s:
Hängt Syncthing, bleiben die Felder unbekannt, statt den Daemon zu blockieren.

**Frisch aufgenommener Pool.** Das Pool-Protokoll kommt vor dem Index der
anderen Mitglieder für den Datenordner an; dazwischen meldet Syncthing den
Datenordner als idle mit leerem globalem Stand, was als 100 % gelesen würde.
Ein Pool, in den dieses Gerät **in diesem Daemon-Lauf** aufgenommen wurde,
zeigt daher Fortschritt 0, solange Syncthing keinen Inhalt dafür kennt (keine
Dateien, Ordner, Symlinks oder Bytes im globalen Stand); ein Ordner im Zustand
idle zeigt dann den Zustand `sync-waiting` (andere Zustände wie scanning oder
error bleiben, wie sie sind), und für die Sicherung gilt der Pool als nicht
vollständig. Das endet endgültig, sobald irgendein Inhalt bekannt ist, sobald
der Pool kein anderes Mitglied mehr hat oder sobald ein anderes Mitglied 20 s
lang ohne Inhalt verbunden war und den Ordner geteilt hat (`remoteState`
valid); dann ist der Pool leer (ein leerer Ordner schickt keinen Index). Die
20 s zählen ab dem spätesten von Aufnahme, Beginn der aktuellen Verbindung des
Mitglieds (Syncthings `startedAt`) und, falls ein Blick es nicht verbunden
oder nicht teilend sah, dem ersten Blick, der es wieder gültig sieht (ohne
`startedAt`: frühestens ab dem ersten gültigen Blick); ein Blick, der es
nicht feststellen kann (fehlgeschlagene Abfrage, leerer `remoteState`,
Mitglied nicht aufgeführt), ändert nichts. Geprüft wird nur, wenn eine Anzeige
oder die Sicherungsplanung nach dem Pool fragt; der erste Blick lange nach
dem Beitritt zu einem leeren Pool zeigt ihn daher schon synchron. Grenzen:
Ein Teil-Index (Inhalt bekannt, spätere Index-Pakete noch unterwegs) ist nicht
abgedeckt; ebenso wenig ein Beitritt in einen nicht leeren Ordner (die eigenen
Dateien machen den globalen Stand nicht leer, wie bisher); das Mitglied, das
das Warten beendet, kann selbst noch nichts haben (zum Beispiel, weil es
beitrat, während das Mitglied mit dem Inhalt offline war), und die 20 s sind
eine Faustregel (ein erstes Index-Paket, das über eine sehr langsame oder
ausgelastete Verbindung länger braucht, wird nicht abgewartet): In beiden
Fällen zeigt der Pool, was Syncthing meldet, wie bisher; ein Gerät, das
aufgenommen wurde, während kein anderes Mitglied verbunden ist, zeigt
`sync-waiting`, bis eines verbunden ist; nach einem Daemon-Neustart gilt die
Regel für diesen Pool nicht mehr (`internal/pool/contentwait.go`).

### Verlauf (`blackup pool history`)

Ein Leser an der Seite (`internal/history`) liest `LocalChangeDetected`/
`RemoteChangeDetected` aus Syncthings Event-Strom, ohne selbst einen Reconcile
auszulösen, und führt **einen** eigenen `since`-Cursor für alle Pools
(getrennt vom Cursor der Hauptschleife); Ereignisse werden über die Ordner-ID
dem Pool zugeordnet. Jeder Eintrag landet in
`<state>/history/<pool-id>.jsonl` (30 Tage/10 000 Einträge, bei 20 %
Überhang gekürzt). Ein Eintrag `action: gap` markiert Unvollständigkeit
ehrlich, statt sie zu verstecken: nach einem unerwarteten Neustart (Ereignisse
aus dem laufenden Poll werden verworfen, da sie zum alten oder neuen Prozess
gehören könnten), bei einem Schreibfehler oder wenn ein Poll auf die
serverseitige Obergrenze von 1000 Ereignissen stösst (mehr verpasste
Änderungen zwischen zwei Polls, als diese Grenze noch rekonstruieren kann).
Bei einem blossen Poll-Fehler macht der Leser mit derselben Event-ID weiter,
statt Einträge doppelt zu schreiben.

### Statistik (`blackup stats`, `blackup pool stats`)

Syncthing zählt Bytes pro Verbindung nur seit deren letztem Aufbau; der Daemon
addiert die Zuwächse daher jede Minute in `<state>/stats.json` (90 Tage
Tageswerte). Ein Absinken des Zählers (ein Neustart **oder** eine echte
Trennung) wird wie ein Neustart behandelt: Der neue,
niedrigere Wert zählt ab dann voll, und der Zuwachs seit der letzten Messung
vor der Trennung geht verloren. Wird eine Verbindung zwischen zwei Messungen
getrennt und neu aufgebaut und liegt der neue Zähler bei der nächsten Messung
schon über dem zuletzt gemessenen Wert R, erkennt der Daemon kein Absinken,
und bis zu R Bytes gehen verloren (begrenzt, selten; die Statistik ist eine
Anzeige, keine Abrechnung). "Zuletzt vollständig synchron" pro Mitglied wird
im Tick nur für **verbundene** Mitglieder abgefragt (getrennte ändern sich
ohnehin nicht) und in `pool show` als "LAST SYNCED" angezeigt.

### Pool-Ereignisse (`blackup pool events`)

`ledger.MergeTrace` liefert zusätzlich für jedes Ereignis, ob und warum es im
Merge nicht zählte, mit genau den Texten aus `internal/ledger` (`author was
not a member at that time`, `invalid data`, `device was not a member`,
`before the pool was created`, `pool already created`, `unknown event type`);
`pool events` zeigt das Ledger damit lesbar in totaler Ordnung. Das
Pool-Geheimnis wird nie ausgegeben: Für `created` und `secret_rotated` liest
`describeEvent` die Nutzlast des Ereignisses bewusst gar nicht erst (eine
strukturelle Garantie, nicht nur "wird nicht formatiert").

<a id="10-backup-benachrichtigungen-versionen"></a>

## 10. Sicherung, Benachrichtigungen, Versionen

Phase 3 fügt drei Dinge hinzu, die wie der Hub **ohne
Hub-Sonderlogik** im Code existieren: Ein Gerät sichert, wenn dort
`backup init` gelaufen ist; es meldet, wenn dort Kanäle eingerichtet sind; es
fragt einen Hub, wenn dort `backup remote set` gelaufen ist. Bedienung:
[`backup.de.md`](backup.de.md), Hub-Betrieb: [`hub.de.md`](hub.de.md)
Abschnitt 8.

### Pakete

| Paket | Verantwortung |
|---|---|
| `internal/borg` | Interface `Borg` und `Exec` (ruft borg 1.4.5 auf: Umgebung, `--log-json`, Rückgabecodes, Fehlerklassen "configuration"/"lock"/"transient"), Archivnamen, Ziel-URLs, Ausschlüsse (`Excludes`, `IsInternal`); `borgfake` als In-Memory-borg für Tests mit echter Prune-Semantik |
| `internal/backup` | `backup.json`, Passphrase, Status und Lauf-Log pro Pool; `Decide` (reiner Zustandsautomat: jetzt sichern / warten / pausieren); `Runner` (ein Durchlauf create → prune → compact mit Leer-/Schwund-Schutz und Lock-Regel); `Index` (Dateiliste pro Archiv); `Manager` (Tick-Schleife, API, Alarme, borg-Slot); `Catalogues` (hält pro Pool einen Katalog passend zum Index) |
| `internal/catalogue` | die zusammengeführte Liste aller Archive eines Pools: Aufbau, schrittweises Nachführen, kompakte Kodierung mit Obergrenzen, Revision; kennt weder Index noch Versionen |
| `internal/notify` | `notify.json`; `Center` (Alarme, `alarms.jsonl`, einmal melden, quittieren, lösen, Verlauf); `Outbox` (Zustellung mit Wiederholung, je Kanal unabhängig); Kanäle ntfy, Mail, Kuma; Prüfungen von Speicherplatz und "nicht gesehen"; `Service` (Tick, Kuma-Zustand, API) |
| `internal/versions` | Versionslisten aus `.stversions`, Katalog und Hub; der Explorer (Stände, Ordner, Suche, Verlauf); die Kopie des Hub-Katalogs auf dem Gerät; `--at`-Auswahl; Vorschau der Wiederherstellung, Wiederherstellungs-Jobs, Kopie neben dem Original; `Extract` (gehärteter tar-Extraktor über `os.Root`); `Service` für all das, Hub-Verbindung (`remote.json`, `HubCall`) und die Hub-Seite von `remote-serve` |
| `internal/remote` | Protokoll Client ↔ Hub: Anfragen kodieren/prüfen (`Encode`, `Decode`, `Validate`), ssh-Client, `Server` mit Mitgliedschaftsprüfung und Alarmfilter |
| `internal/capped` | Puffer mit Obergrenze für Antworten vom Hub |

`pool` gibt der Sicherung pro Pool die Mitgliedschaft, "lokal vollständig"
und die letzte Änderung (`BackupPools`), und dem Hub die Mitgliedschaftsprüfung
(`IsMember`, `PoolsOf`). Die API ist in vier Dienste aufgeteilt (`Service`,
`BackupService`, `NotifyService`, `VersionService`); ein Dienst, der nicht
starten konnte, fehlt, und seine Routen antworten "… is not available", statt
den Daemon anzuhalten.

### Datenfluss Sicherung: Tick → Decide → Runner → Index

```
backup.Manager.Loop (every minute, backup_tick_s)
  └─ BackupPools (deadline 30 s): member? complete? last change?
       └─ Decide(status, settings, pool, now) → run | wait | pause
            └─ Runner (in the borg slot, ≥ 1 s after the last run)
                 ├─ empty guard → SUSPICIOUS, no borg
                 ├─ InRun from an aborted run → break-lock
                 ├─ borg create  (archive <pool>-<UTC>, exclusions)
                 ├─ Index.Write  (file list of the new archive) → Catalogues.Added
                 ├─ shrink guard → suspend prune, SUSPICIOUS
                 ├─ borg prune   → Index.Remove → Catalogues.Dropped
                 ├─ borg compact (at most every 7 days)
                 └─ borg list    → Catalogues.Reconciled (archives without a list)
            └─ status, run log, alarms (Center.Sync "backup:")
```

Nach jedem Lauf liest der Manager Einstellungen und Pool-Liste neu, sodass ein
langer Lauf nicht auf einem alten Stand weiterentscheidet. Ein Pool, der aus
der Liste verschwindet, wird `DISABLED` (seine Alarme werden gelöst). Der
**borg-Slot** (ein Kanal mit Platz für einen Job) stellt sicher, dass pro
Gerät immer nur ein borg läuft: Sicherung, `enable`, `reindex` und der Export
für eine Wiederherstellung warten aufeinander; `Busy()` nennt den laufenden
Job. Beim Herunterfahren: den Backup-Kontext abbrechen (borg bekommt SIGINT),
notify stoppen, die API schliessen, bis zu 35 s auf borg warten (die Unit
gibt dem Daemon dafür `TimeoutStopSec=120`). Die Backup-Alarme werden nach
jedem Lauf und zusätzlich jede Minute neu bewertet (eigene Goroutine neben
`Loop`), sodass ein stundenlanger Lauf den Alarm eines anderen Pools nicht
aufhält.

borg läuft mit `TZ=UTC`, `LANG=C.UTF-8`, `BORG_EXIT_CODES=legacy`, eigenem
`BORG_BASE_DIR`, ohne geerbte `BORG_*`-Variablen, die Passphrase über
`BORG_PASSPHRASE_FD=3`; für `ssh://`-Ziele zusätzlich `BORG_RSH` (nur der
Hub-Schlüssel, `BatchMode`, `StrictHostKeyChecking=yes`) und
`BORG_REMOTE_PATH` (Standard `borg-1.4`).

### Datenfluss Benachrichtigungen: Prüfungen → Center → Outbox → Kanäle

```
Checker (Sync per key prefix)            Center (alarms.jsonl)         Outbox → channels
  backup.Manager       "backup:"  ─┐
  disk space (statfs)  "disk:"    ─┤→ new / resolved / reminder ─→ per channel in parallel:
  not seen             "stale:"   ─┤                                ntfy, mail (retry
  ignored files kept   "ignored:" ─┤                                1/5/15 min, hourly, 24 h)
  own problems         "notify:"  ─┘
                                     └→ oldest unresolved alarm ─→ Kuma up/down
                                                                     (every 10 min + on change)
```

Jeder Checker meldet den vollständigen Zustand seiner Schlüssel mit
`Sync(prefix, current conditions)`; das Center legt neue Alarme an, löst
verschwundene und schreibt jedes Ereignis (`raise`, `ack`, `resolve`,
`remind`, `notified`) nach `alarms.jsonl`. Die Outbox stellt pro Kanal zu und
meldet jede Zustellung zurück (`notified`); beim Start sendet das Center
erneut, was jünger als 24 h ist und einem Kanal noch nicht zugestellt wurde.
Ein Kanal, der hängt oder fehlschlägt, hält die anderen nicht auf.

### Datenfluss Versionen und Wiederherstellen

`pool versions` sammelt Versionen aus `.stversions` (lokal), aus dem
**Katalog** (auf dem sichernden Gerät, also ohne Storage-Box-Zugriff beim
Auflisten) und, auf einem Client mit Hub, vom Hub. Gleiche Dateiversionen aus
mehreren Archiven sind eine Zeile; "gleich" heisst Grösse und Änderungszeit,
wobei eine Abweichung von bis zu 1 µs (borg rundet in seinen Listen) oder
abgeschnittene Sekunden (in dem, was borg exportiert) nicht zählen.
`pool restore` plant pro Pfad eine Quelle (lokale Datei, Archiv, Hub) und
schickt jede als **tar-Strom** durch `Extract`: lokale Versionen über
`archive/tar` (durch das `os.Root` des Pools, Symlinks als Symlinks, nie durch
Symlink-Ordner), Archive über `borg export-tar`, Hub- und Archivversionen auf
dem Client über ssh.

### Der Katalog

Der Archivindex hat pro Archiv eine vollständige Dateiliste, meist mit
demselben Inhalt. Der Katalog führt sie zusammen: jede unterschiedliche Version
eines Pfads mit den Archiven, in denen sie vorkommt, dazu die Archive mit ihren
Zeiten. Er liegt auf dem sichernden Gerät in
`<state>/backup/catalogue/<pool-id>.cat` und ist **abgeleitet**: Fehlt er, ist
er beschädigt oder hat er ein anderes Format, wird er aus dem Index neu gebaut,
nie repariert. Jeder Zugriff vergleicht ihn mit dem Index; Sicherung, Prune und
Reindex führen ihn nach, nach einer gewöhnlichen Sicherung ohne alle Listen neu
zu lesen. Während eines Reindex wird der bisherige ausgeliefert. Nach einem
Update baut der Daemon fehlende Kataloge im Hintergrund. Ein Fehler dabei wird
protokolliert und lässt nie eine Sicherung scheitern.

Ein Archiv ohne lesbare Liste gilt als *unbekannt*: Sein Stand wird nicht
angeboten, und seine Lücke datiert nie eine Löschung. Kann es Archive geben, die
nirgends aufgeführt sind (nach einem Neuaufbau, einem abgebrochenen Lauf oder
einer Überraschung im Index), ist der Katalog als *unvollständig* markiert, bis er
mit dem Repository verglichen ist; solange ein Archiv unbekannt ist, gilt die
Liste ebenfalls als unvollständig. Jeder Sicherungslauf vergleicht ihn; nach dem
Start holt der Daemon das für jeden unvollständigen Katalog einmal nach, sobald
kein borg-Job läuft.

Obergrenzen gelten überall, wo eine Liste entsteht, verschickt oder empfangen
wird: Pfade und Link-Ziele 4096 Bytes, 512 Ebenen, Archivnamen 200 Bytes, 2
Millionen Versionen, 2 Millionen Ordner und 256 MiB entpackt. Einzelne Einträge
darüber werden weggelassen (protokolliert, und die Liste gilt als
unvollständig; die Anzahl steht neben der Katalogdatei in
`<pool-id>.cat.leftout`), eine Liste darüber wird als zu gross abgelehnt. Im Arbeitsspeicher braucht eine Liste an der Obergrenze rund
1 GiB; so viel braucht der Daemon auch für einen Pool mit 500 000 Dateien.

### Die Kopie auf dem Gerät

Ein Client eines Hubs fragt diesen mit der Operation `catalogue` (Pool und die
Revision, die er schon hat). Die Antwort ist "unverändert" oder der ganze
Katalog, komprimiert, und in beiden Fällen die Versionen, die der Hub in
`.stversions` aufbewahrt, je mit der Angabe, ob die Datei dort noch existiert.
Der Client prüft die Antwort wie jede andere vom Hub (saubere Pfade,
Obergrenzen; höchstens 64 MiB); eine fehlerhafte wird verworfen, und die alte
Kopie bleibt. Die Kopie ist `<state>/catalogue/<pool-id>.json` und nennt den
Hub, von dem sie stammt. Gefragt wird der Hub nur auf Anlass (`pool browse`,
die Liste der Stände des Explorers, eine Vorschau, die den Hub betrifft), pro
Pool höchstens einmal pro Minute; `pool versions` und `pool restore` fragen
`versions` und `export` des Hubs direkt.

### Explorer, Vorschau und Wiederherstellungen

`pool browse` und die Routen des Explorers antworten aus dem Katalog (bzw. der
Kopie) und den hier aufbewahrten Versionen: `POST /v1/explorer/states`,
`browse` und `history`. "Jetzt" ist die Platte dieses Geräts, zusammen mit
Syncthings Baum des Pools, um Gelöschtes von noch nicht Empfangenem zu
unterscheiden. Syncthing verweigert den Baum (HTTP 500), solange der Ordner
pausiert ist, und hat das auch schon aus unbekannten Gründen getan; dann
entscheidet allein die Platte. Fehlt der Pool-Ordner oder sein `.stfolder`,
werden "jetzt", der Verlauf und jede Wiederherstellung in den Pool mit dem Code
`pool_folder_missing` abgelehnt. `POST /v1/restore/preview` wendet die Regeln von `Extract` an,
ohne zu schreiben. `POST /v1/restore/start` startet eine Wiederherstellung als
Job, der dem Daemon gehört und nicht der Anfrage; `GET /v1/restore/job` und
`POST /v1/restore/cancel` verfolgen und beenden ihn (der Zustand eines Jobs
gehört nicht zum Watch-Strom). Pro Pool läuft nur eine Wiederherstellung, ob als
Job oder über `POST /v1/restore`. Der letzte Job eines Pools bleibt bis zum
Neustart des Daemons abrufbar. Ein fehlgeschlagener Job hat neben dem Text einen
Code, wo es einen gibt (`error_code`), ebenso jeder ausgelassene oder verweigerte
Eintrag (`skipped_entries`, `refused_entries`: Pfad, Code und Text derselben
Einträge wie in `skipped` und `reasons`). Eine Kopie, deren Ziel im Ordner
irgendeines Pools liegt, wird mit dem Code `inside_pool` abgelehnt, geprüft
noch einmal beim Start; eine, die blackup nicht schreiben darf, scheitert mit
`no_permission`. Mit `new_folder` legt die Wiederherstellung das Ziel selbst an
und scheitert mit `target_exists`, wenn der Name vergeben ist.

Eine **Kopie neben dem Original** wird in
`.stversions/.blackup-restore-<random>/` innerhalb des Pools entpackt: Syncthing
scannt `.stversions` nicht, und die Sicherung schliesst es aus. Normalerweise
liegt es auf dem Dateisystem des Pools, sodass die fertige Kopie ihren Namen
durch ein einziges Umbenennen bekommt, das nichts ersetzt; sonst wird die Kopie
abgelehnt. Weil Syncthing beim Aufräumen alter
Versionen auch diesen Ordner besucht, behalten Dateien, deren Pfad wie eine
aufbewahrte Version aussieht, einen temporären Namen, bis die Kopie vollständig
ist, und Ordner enthalten einen Platzhalter. Eine Prüfung, bevor die Kopie ihren
Namen bekommt, lässt die Wiederherstellung scheitern, falls etwas entfernt
wurde; eine letzte nach dem Umbenennen nennt nur noch, was fehlt. Beim Start
entfernt der Daemon die Arbeitsordner, die älter sind als er selbst: Eine
Wiederherstellung gehört zu genau einem Daemon, also ist keiner davon in
Gebrauch. Als solcher zählt nur ein Ordner mit genau dem Namen, den blackup
vergibt, und mit dem Platzhalter darin.

### Client über den Hub: Client → ssh → remote-serve → Daemon

```
Client (pool versions/browse/restore, notify status/history/ack)
  └─ ssh -i <restore-key> -T <hub> "blackup-remote-v1 <base64url-JSON>"
       Hub: authorized_keys command="… blackup remote-serve --device <id>",restrict
         └─ remote-serve: reads only SSH_ORIGINAL_COMMAND, validates, calls the local daemon
              └─ remote.Server.Serve: member? → versions | catalogue | export | alarms | alarm-history | ack | info | backup-info | backup-set
                   └─ export: borg export-tar or tar from .stversions → stdout → client → Extract
```

Der Client löst `--at` selbst auf und fordert eine konkrete Version an
(`hub:…` oder `backup:…`); der Hub fragt nie einen eigenen Hub. Fristen: ssh
`ConnectTimeout=5`, `ServerAliveInterval=15` ×3; Alarme 15 s,
Versionslisten 120 s, ein Export hat keine Gesamtfrist. Schreibt der Hub 2 min
lang nichts mehr an einen Client, der nicht liest, bricht er den Export ab
und gibt den borg-Slot frei; `remote-serve` endet spätestens nach 3 min. Die
Operationen `backup-info` und `backup-set` sind in §11 beschrieben.

### Dateien

| Ort (unter `<state>`, mit `BLACKUP_HOME` direkt darunter) | Inhalt |
|---|---|
| `backup/backup.json` | Ziel, SSH-Schlüssel, `remote_path`, Standardwerte, pro Pool `enabled` + Abweichungen |
| `backup/passphrase` | Passphrase (32 Zufallsbytes, base64url) |
| `backup/status/<pool-id>.json` | Zustand, letzter Lauf/Erfolg, Fehler, Archive, Grösse, Marker (`in_run`, `shrink_hold`, `index_stale`, `next_attempt`, `last_compact`) |
| `backup/runs/<pool-id>.jsonl` | Lauf-Log (letzte 2000 Läufe) |
| `backup/catalogue/<pool-id>.cat` | Katalog eines Pools, aus dem Index abgeleitet ([oben](#der-katalog)) |
| `backup/index/<pool-id>/<16 hex>.jsonl.gz` | Dateiliste eines Archivs: Name = erste 16 Hex-Zeichen von sha256(Archivname); Kopfzeile mit Archivname und Zeit, Prüfzeile `#blackup-index-end items=… gz=…` am Ende |
| `backup/borg/` | `BORG_BASE_DIR` (Cache, Sicherheitsordner) |
| `notify/notify.json` | Kanäle, Ereignisauswahl, `alarm_after`, `disk_min_free`, Erinnerung, "nicht gesehen" pro Gerät; Geheimnisse nur als Dateipfade |
| `notify/alarms.jsonl` | Alarmereignisse, nur anhängen; gelöste Alarme älter als 365 Tage werden beim Start verdichtet |
| `notify/ntfy-topic` | mit `--generate-topic` erzeugtes Topic |
| `remote/remote.json` | das Hub-Ziel eines Clients (`backup remote set`) |
| `catalogue/<pool-id>.json` | Kopie eines Clients von der Liste früherer Versionen eines Pools auf dem Hub (samt Dateinamen), mit dem Hub, von dem sie stammt; wird mit der Hub-Einstellung oder beim Verlassen des Pools gelöscht |
| `remote/id_ed25519` | Wiederherstellungs-Schlüssel, nur mit `BLACKUP_HOME`; sonst `~/.ssh/blackup_restore` |
| `backup/remote-settings.json` | nur Hub: der Schalter für Remote-Einstellungen und seine unteren Grenzen (§11) |

Ordner 0700, Dateien 0600. Eine kaputte `backup.json`, `notify.json` oder
`alarms.jsonl` hält den Daemon nie an: Sicherung und Benachrichtigungen laufen
in einem reduzierten Modus weiter und melden das als Alarm
(`backup:config-file`, `notify:config-file`, `notify:alarm-log`); die
Synchronisation hat Vorrang. Eine unlesbare Status-Datei hält nur ihren Pool
an (Alarm `backup:<pool-id>:status`), die anderen laufen weiter.

### Sicherheitsgrenzen

- **Erzwungener Befehl:** Der Wiederherstellungs-Schlüssel eines Clients
  steht auf dem Hub nur mit `command="env XDG_RUNTIME_DIR=…
  [BLACKUP_HOME=…] <binary> remote-serve --device <id>",restrict`: keine
  Shell, kein Forwarding, kein pty. `remote-serve` liest nur
  `SSH_ORIGINAL_COMMAND`.
- **Strenge Anfrageprüfung** (`remote.Validate`, auf beiden Seiten): base64url
  ohne Padding, höchstens 64 KiB, nur die Felder der jeweiligen Operation,
  Format der Pool-ID, Pfade exakt `CleanRel`-sauber (kein `..`, nichts
  Absolutes, nicht `.stversions`/`.stfolder`), Versions-IDs gegen ein festes
  Muster, `--at` wird abgewiesen (der Client löst es auf).
- **Mitgliedschaftsprüfung bei jeder Anfrage:** `versions`/`catalogue`/`export` nur für
  Pools, in denen das Gerät laut Ledger des Hubs **aktuell** Mitglied ist; der
  Pool wird über die exakte ID gesucht (kein Namensvergleich). Ein Client sieht
  Alarme nur für seine Pools, seinen eigenen "nicht gesehen"-Hinweis und eine
  feste Liste allgemeiner Hub-Alarme; `ack` betrifft nur sichtbare Alarme und
  nur lokal (wird nie an den Hub des Hubs weitergegeben).
- **Last:** höchstens 3 gleichzeitige `versions`/`catalogue`/`export` pro Hub, eine Antwort auf `catalogue` höchstens 3 Minuten; weitere
  werden sofort mit "busy" abgewiesen.
- **Kanäle nur verschlüsselt:** ntfy- und Kuma-URLs nur `https://` (`http://`
  nur zu Loopback); Kanaltitel (ntfy) enthalten keine Pfade.
- **Geheimnisse bleiben auf dem Hub:** Passphrase und Storage-Box-Schlüssel
  verlassen ihn nie; Kanalgeheimnisse erscheinen nie in Logs, Fehlertexten
  (geschwärzt, gekürzt) oder der `--json`-Ausgabe anderer Befehle.
- **borg-Argumente:** Pfade vom Client stehen hinter `--` und als `pp:<path>`
  bei `borg export-tar` (keine Option, kein Muster).
- **`os.Root` beim Entpacken:** `Extract` schreibt ausschliesslich über
  `os.OpenRoot(target)`; keine absoluten Pfade, kein `..`, nichts durch
  Symlinks, keine Symlinks aus dem Ziel heraus oder nach
  `.stversions`/`.stfolder`, keine Gerätedateien/Hardlinks/Sparse-Einträge,
  ein abgebrochener Strom (ohne tar-Endemarke) ist ein Fehler. An Ort und
  Stelle wird nie etwas gelöscht: Die neue Datei wird vollständig ohne
  Namen (`O_TMPFILE`) in ihrem Ordner geschrieben und bekommt ihn dann in einem
  Schritt, der nichts ersetzt. Syncthing löscht aus einem Ordner, der auf einem
  anderen Gerät gelöscht wurde, alles mit seinen temporären Namen; dort wäre ein
  solcher Name also nicht sicher. Ein Ordner, der inzwischen verschwindet, wird
  wieder angelegt. Ist schon eine Datei da, bekommt die neue für einen Moment den
  Namen `.syncthing.<name>.<random>.tmp`, die alte wird per Hardlink nach
  `.stversions` gesichert, dann wird die neue atomar darüber umbenannt. Auf einem
  Dateisystem ohne `O_TMPFILE` wird die neue Datei von Anfang an unter diesem
  Namen geschrieben.
- **Ziel ausserhalb aller Pools:** Eine Wiederherstellung ohne `--in-place` oder
  `--beside` verweigert jedes Ziel im Ordner eines Pools, dieses oder eines
  anderen (auch über Symlinks geschrieben, oder wenn der Ordner nicht da ist).

## 11. GUI

Phase 4 fügt eine Desktop-GUI als zweiten
Client des lokalen Daemons hinzu. Bedienung und Installation:
[`gui.de.md`](gui.de.md). Wie die CLI hat die GUI keine eigene Geschäftslogik:
Alles, was sie kann, kann auch die CLI, und der Daemon prüft jede Eingabe.

### Komponenten

```
┌──────────── blackup-gui (Tauri 2) ─────────────┐
│ Svelte 5 + TS: views, stores, tray menu         │
│   └ lib/api.ts  ← types generated from Go DTOs  │
│        │ invoke("api", …) / Channel("watch")    │
│ Rust shell: socket forwarder, watch stream,     │
│   tray, notifications, autostart,               │
│   single instance, daemon start                 │
└────────────────────┬────────────────────────────┘
                     │ HTTP/JSON over Unix socket
┌────────────────────▼────────────────────────────┐
│ blackup daemon (Go)                             │
│   + GET /v1/watch, + api_level in /v1/status    │
│   + remote operations for backup settings       │
└─────────────────────────────────────────────────┘
```

Die GUI liegt im selben Repository unter `gui/` (`gui/src` Svelte,
`gui/src-tauri` Rust). Der Generator `tygo` (`tygo.yaml`, `make gen-ts`)
schreibt `gui/src/lib/gen/model.ts` aus `internal/model`; die Datei ist
eingecheckt und wird nie von Hand bearbeitet, und `make check-gen` scheitert,
wenn sie vom Go-Code abweicht.

### Datenfluss: watch

Die GUI pollt nicht. Der Daemon meldet Änderungen über `GET /v1/watch`
(Server-Sent Events):

```
trigger                      coalesce       evaluate                      distribute
 reconcile tick          ─┐
 mutating API request    ─┼→ 500 ms window → fingerprint per topic ──────→ revision +1,
 (POST/PUT/DELETE)        │                  (hash of canonical JSON)       event to all
 alarm raised/resolved/   ─┘                  status pools conflicts         subscribers (SSE)
 acknowledged                                 alarms backup                          │
                                                                                     ▼
Rust shell: SSE connection ─→ Tauri channel ─→ Svelte stores (reload the topics named) ─→ views, tray
```

- **Zusammenfassung** (`model.WatchSummary`): `overall` ist `ok`, `syncing`,
  `problem` oder `paused` (`paused` schlägt `problem` schlägt `syncing` schlägt
  `ok`, §13), dazu die Zähler
  `pools`, `syncing_pools`, `conflicts`, `alarms_unacked` und eine kurze Liste
  `problems`, sodass Tray-Tooltip und Benachrichtigungen keine weitere Anfrage
  brauchen. Nur nicht quittierte Alarme der Schwere `alarm` zählen; Hinweise
  färben das Tray nie orange. "Läuft nicht" kennt nur die GUI (Strom nicht
  erreichbar). Die Zusammenfassung kennt nur die Alarme dieses Geräts; die GUI fragt die des
  Hubs alle 5 Minuten ab und nimmt die nicht quittierten in Übersicht und Tray auf.
- **Themen** sind genau `status`, `pools`, `conflicts`, `alarms`, `backup`.
  Ändert sich mindestens ein Fingerabdruck, steigt die Revision um 1, und jeder
  Abonnent bekommt ein Ereignis mit den geänderten Themen.
- **Die Auswertung kostet nichts:** Sie startet nichts Teures (kein
  Dateisystem-Scan, keine Hub-Anfrage) und liest nur vorhandenen Zustand.
  Konfliktkopien zählt ein Hintergrund-Durchlauf höchstens einmal pro 60 s
  (von jedem Reconcile-Tick angestossen); die Auswertung liest nur die
  zwischengespeicherten Zahlen. Alarme in der Zusammenfassung sind die
  eigenen dieses Geräts; Hub-Alarme gehören nicht zu `watch`.
- **Protokoll:** `event: change` mit `data: {"boot":"…","rev":42,"topics":[…],"summary":{…}}`.
  Das erste Ereignis nach dem Verbinden trägt den aktuellen Stand und alle
  Themen. `boot` sind 16 zufällige Hex-Zeichen pro Daemon-Start; bei einem
  neuen `boot` lädt die GUI alles neu. Ein Kommentar `: ping` alle 15 s ist der
  Herzschlag. Höchstens 8 gleichzeitige Abonnenten (der 9. bekommt `conflict`);
  pro Abonnent wird nur das neueste Ereignis gepuffert, mit zusammengeführten
  Themen. Beim Herunterfahren des Daemons werden alle Ströme geschlossen,
  sodass offene Ströme das Herunterfahren nicht verzögern.
- **Rust-Seite:** Die Hülle hält die SSE-Verbindung und reicht Ereignisse über
  einen Tauri-Kanal an die Oberfläche weiter. Bei Verlust ist der Zustand
  "daemon down", mit Wiederverbindungs-Backoff 0,5 s, 1 s, 2 s, 4 s, 8 s,
  danach höchstens 10 s; eine Verbindung ohne ein einziges Byte während 45 s
  gilt als tot. Nach einer Wiederverbindung oder einem neuen `boot` laden alle
  Stores neu.

### API-Stufe

`StatusView` trägt `api_level` (Ganzzahl). Daemons vor Phase 4 senden das Feld
nicht, was als Stufe 1 gilt. Phase 4 setzt Stufe 2 (`/v1/watch`,
Remote-Einstellungen, `model.APILevel`), v0.5 Stufe 3 (Konflikte auflösen),
v0.6 Stufe 4 (Angaben pro Konfliktdatei, Git-Einstellungen, Updates,
Hub-Version), v0.7 Stufe 5 (Pause), v0.8 Stufe 6 (Explorer für frühere
Versionen: `/v1/explorer/states`, `browse`, `history`; Wiederherstellungen, die im
Daemon laufen: `/v1/restore/preview`, `start`, `job`, `cancel`), v0.8.1 Stufe 7 (Alarme mit
`code` und `args`, die die GUI übersetzt, siehe `model.AlarmCodes`;
`target_codes`; `software` beim Anlegen eines Pools). Die GUI kennt die Mindeststufe, die
sie braucht, und zeigt bei einem älteren Daemon "blackup ist älter als
dieses Fenster", statt einzelner Fehler. Jede spätere API-Erweiterung, auf die sich
die GUI stützt, erhöht die Stufe; Endpunkte werden nie stillschweigend
umdefiniert.

### Weiterleitungs-Erlaubnisliste

Der einzige Weg von der Oberfläche zum Daemon ist der Rust-Befehl
`api(method, path, body)`, der an den Socket weiterleitet und Status,
JSON-Antwort und die Hinweis-Header zurückgibt. Er erlaubt:

- nur die Methoden `GET`, `POST`, `PUT`, `DELETE`;
- nur Pfade mit dem Präfix `/v1/`, ohne `..`, nicht `/v1/remote/serve`,
  `/v1/backup/init` (Passphrase und Papierschlüssel bleiben auf der
  Kommandozeile), `/v1/watch` (dafür gibt es einen eigenen Befehl),
  `/v1/restore` oder `/v1/versions` (für die Kommandozeile und Fenster vor 0.8),
  höchstens 2048 Bytes;
- einen Anfragekörper von höchstens 1 MiB, eine Daemon-Antwort von höchstens
  64 MiB (eine Fehlerantwort auf `/v1/watch` wird bis 64 KiB gelesen);
- ein Timeout von 30 s; lange Anfragen (`POST /v1/restore/preview`, `POST
  /v1/explorer/states`, `POST /v1/backup/run`, `GET|POST
  /v1/backup/hub-settings`, `POST /v1/notify/test`) bekommen 30 min.

Das `watch`-Abonnement und die anderen eigenen Befehle (Tray,
Benachrichtigungen, Daemon-Start, Einstellungen, Zustand, App-Info) sind
getrennte Tauri-Befehle mit festen Argumenten.

### Datenfluss: Backup-Einstellungen von einem Client (Remote-Einstellungen)

Ein Client ändert die Backup-Einstellungen eines Pools auf dem Hub, nie
umgekehrt und nur, wenn der Hub es erlaubt:

```
GUI "Hub & backup" / CLI (backup set <pool> --via-hub …)
  └─ client daemon: POST /v1/backup/hub-settings
       └─ ssh (forced command, as in §10) → hub: remote-serve
            └─ remote.Server: operation backup-set (backup-info is read-only and always allowed)
                 └─ guard rules: switch allow? member of the pool? only patch fields?
                    values within the lower/upper limits? → backup manager applies the patch
                      └─ notice via the configured channels + entry in backup log and hub log
```

`GET /v1/backup/hub-settings` nimmt denselben Weg mit der nur lesenden
Operation `backup-info`: Für die Pools, in denen das anfragende Gerät Mitglied
ist, liefert sie Sicherung an/aus, den letzten Lauf (den Sicherungsstatus des
Pools, wie ihn `backup status` zeigt, mit dem Sicherungsziel ersetzt durch
`<backup target>`), die wirksamen Einstellungen, den Schalterzustand und die
unteren Grenzen. Der Hub-Schalter (`blackup backup remote-settings
allow|deny|status`) existiert nur lokal auf dem Hub (einer SSH-Shell), wird in
`backup/remote-settings.json` gespeichert und steht standardmässig auf `deny`;
keine `remote-serve`-Operation kann ihn erreichen. Bei `deny` antwortet der Hub
mit dem Fehlercode `remote_settings_denied`, ein alter Hub ohne die Operation
mit `hub_unsupported`; der Code überquert den SSH-Sprung als
`error: [<code>] <message>`. Einen Hub, den der Client nicht erreicht oder
dessen Antwort er nicht lesen kann, meldet der Client-Daemon selbst als
Konflikt mit dem Code `hub_unreachable`. Regeln und Grenzen im Detail:
[`backup.de.md`](backup.de.md) und [`hub.de.md`](hub.de.md) Abschnitt 8.

### Sicherheitsgrenzen der GUI

- Kein neuer Netzwerkport. Der Socket bleibt nur dem eigenen Benutzer
  zugänglich; die GUI erweitert die Angriffsfläche nicht über das hinaus, was
  die CLI kann.
- Die obige Weiterleitungs-Erlaubnisliste; `remote/serve` ist von der GUI aus
  nicht erreichbar.
- Minimale Tauri-Berechtigungen: kein Dateisystem- und kein Shell-Plugin für
  die Oberfläche; Ordnerwahl nur über den Dialog (nur Ordner); das Starten des
  Daemons ist ein fester Rust-Befehl ohne von der Oberfläche gewählte
  Argumente (der Programmpfad kommt aus `gui.json`).
- Strenge Content Security Policy, keine Inhalte Dritter, externe Links nur
  über den System-Browser.
- Einladungscodes erscheinen nie in Logs oder Benachrichtigungen; die
  Zwischenablage wird nach 60 s geleert, wenn sie noch den Code enthält.
- `backup init`, Passphrase und Papierschlüssel bleiben ausserhalb der GUI.
- Remote-Einstellungen nur mit dem Hub-Schalter und den Wächterregeln; der
  Standard ist `deny`.

## 12. Updates

Bedienung: [`operation.de.md`](operation.de.md) Abschnitt 2.1. Der Daemon
*sucht* nur nach einem neuen Release; Dateien ersetzt der Prozess `blackup
update`, den auch die GUI startet. Der Daemon ersetzt sich also nie selbst, und
ein Update läuft weiter, wenn der Daemon oder das Fenster endet.

```
daemon: update.Checker (once a day, on request) → api.github.com, latest release
          └─ state/update.json → GET /v1/update → notice in status, overview, one notification

blackup update
  lock → finish an update that was cut off → look for the release → ask
   → download → SHA256SUMS → run the new program once ("version")
   → keep the old files (update/previous) → look for the daemon again
   → replace, each file with one rename, the program last
   → restart → the new version answers? ── yes → done
                                         └─ no → old files and config.json back, old version runs
```

- **Was aktualisiert wird:** nur, was `install.sh` nach `~/.local` legt, nach
  denselben Regeln (GUI nur, wenn installiert; eine maskierte Unit bleibt
  maskiert; ein gestoppter Daemon bleibt gestoppt). Ein Build aus einem
  Checkout, ein Paket, ein Entwicklungs-Build und ein älteres Release werden
  verweigert, ebenso eine Installation mit der Datei `managed-by` neben
  `config.json`: Die legt `setup.sh` auf dem Hub an. Sie ist kein Schlüssel in
  `config.json`, weil ältere Versionen unbekannte Schlüssel verweigern und nach
  einem Rückfall nicht laufen könnten.
- **Der Daemon** wird über seinen Socket gefunden und muss das installierte
  Programm sein. Als systemd-Unit startet ihn systemd in einem Auftrag neu,
  sonst startet er mit seiner eigenen Umgebung und seinem Ordner in einer
  eigenen Sitzung. Jeder Prozess wird an Nummer und Startzeit erkannt. Ist der
  Daemon eine Unit, systemd aber nicht erreichbar, ändert sich nichts.
- **Zurück:** Die neue Version hat 60 s Zeit zu antworten, und 60 s mehr,
  solange sie meldet, dass sie auf ihr Syncthing wartet. Ein neuer Daemon, der
  nicht endet, wird abgeschossen. Die alten Dateien bleiben als Hardlinks
  erhalten, der Rückweg braucht also keinen Speicherplatz.
- **Abgebrochen** (Stromausfall, abgeschossen): `update/previous/update.json`
  besteht von kurz vor der ersten ersetzten Datei bis zum Schluss. Damit bringt
  das nächste `blackup update` den Neustart zu Ende oder geht zurück und startet
  einen Daemon, der vorher lief.
- **Ein Release zurück:** Eine neue Version muss ihre Daten für die vorherige
  lesbar lassen. `make integration-prev` prüft das mit dem echten Programm des
  vorherigen Release.
- **Hub:** Clients sehen seine Version über die nur lesende
  `remote-serve`-Operation `info`; aktualisiert wird er nur mit `setup.sh`.

Akzeptierte Grenzen: `SHA256SUMS` kommt vom selben Ort wie die Dateien, findet
also beschädigte Downloads, aber kein übernommenes GitHub-Konto (Releases sind
nicht signiert). Die tägliche Prüfung zeigt GitHub die IP-Adresse dieses
Geräts; sie lässt sich abschalten.

## 13. Pause

Bedienung: [`operation.de.md`](operation.de.md) Abschnitt 6.

**Zustand.** `pause.json` im State-Ordner (seit, bis, wann die letzte endete),
eine eigene Datei, weil `config.json` unbekannte Schlüssel ablehnt und einen
älteren Daemon anhalten würde. `POST /v1/pause` (Körper `{"until": …}`, leer:
bis zum Fortsetzen) und `POST /v1/resume`; Status und Watch-Zusammenfassung
tragen `paused`, `paused_since`, `paused_until`, und solange Syncthing noch nicht
gefolgt ist, `pause_change` (`stopping`, `starting`, `failed`) mit `pause_error`.

**Syncthing wird beendet, nicht angewiesen zu pausieren.** Alle Ordner und
Geräte in einem laufenden Syncthing zu pausieren wurde zuerst gemessen, mit einem
Prototyp: Es nahm 56 % der CPU-Zeit und 29 % der Weckvorgänge des Leerlaufs weg.
Den Prozess zu beenden, wie umgesetzt, nimmt 98 % und 99 % weg: je 10 Minuten
0,03 s CPU-Zeit statt 1,8 s, und 0,6 Weckvorgänge je Sekunde statt 59, Daemon und
Syncthing zusammen, mit einem Pool von 20'000 kleinen Dateien.

**Engine** (`internal/daemon/engine.go`). Eine Goroutine bringt Syncthing auf
das, was die Pause jetzt sagt, sodass sich schnelle Pausen und Fortsetzungen
nicht überschneiden. Zum Beenden sperrt sie zuerst den gemeinsamen Client (jede
Anfrage, auch laufende, scheitert mit dem Code `syncthing_not_ready`), dann
beendet der Supervisor den Kindprozess; beides zählt nicht als Neustart. Zum
Starten setzt sie den Supervisor fort, wartet auf die API, prüft die Geräte-ID
gegen das Zertifikat und setzt die Optionen mit einem eigenen Client, und erst
dann gibt sie den gemeinsamen frei. Ein Start scheitert nach 90 s ohne Antwort,
nach drei Abbrüchen des Prozesses oder bei falscher Geräte-ID (dieser Prozess
wird beendet); er wird alle 30 s erneut versucht. Dieselbe Prüfung alle 30 s
vergleicht die Wanduhr mit dem Ende, weil ein Timer stillsteht, während der
Rechner schläft.

**Wer damit umgeht.**

- Ein pausiert startender Daemon nimmt seine Geräte-ID aus dem Zertifikat und
  bedient die API ohne Syncthing.
- `pool.Manager.Tick` tut nichts. Aktionen, die die anderen brauchen, werden
  abgelehnt, bevor sie beginnen (`paused`, oder `syncthing_not_ready` während
  des Starts). Eine mittendrin erwischte Anfrage ist kein Fehler.
- Was aus dem Schweigen der anderen geschlossen wird (Beitrittsprüfung,
  Austritt, Entfernungs-Hinweis, leerer neuer Pool), beginnt von vorn, wenn
  Syncthing wieder läuft.
- Währenddessen geänderte Ausschlüsse werden direkt in `.stignore` geschrieben,
  und die aller Pools noch einmal, bevor Syncthing startet, weil es vor dem
  ersten Tick scannt.
- Die Konfliktkopien werden nicht neu gezählt (das geht über alle Dateien); ein
  pausiert startender Daemon zählt sie einmal.
- Die Ereignis-Leser enden und beginnen wieder mit Cursor 0 (der neue Prozess
  zählt ab 1). Ein Absturz oder Abschuss rund um eine Pause ist eine Lücke im
  Verlauf, ein geplantes Beenden nicht.
- Der Backup-Planer startet keinen Lauf; der Benachrichtigungsdienst löst nach
  24 h `pause:device` aus, `pause:syncthing`, wenn Syncthing 10 Minuten nach der
  Pause nicht zurück ist, und lässt die "nicht gesehen"-Hinweise bis 10 Minuten,
  nachdem Syncthing wieder läuft, in Ruhe. Beide Alarme bleiben, bis Syncthing
  läuft, und nennen keinen Grund, weil sie das Gerät verlassen. Ein Hub gibt sie
  mit eigenen Texten an die Clients weiter.
- Eine Pause, die in der Zukunft begann (falsche Uhr), wird auf jetzt verschoben
  und behält ihre Länge.

Ältere Versionen ignorieren `pause.json` und synchronisieren; siehe
[`operation.de.md`, 6.6](operation.de.md#66-zurück-zu-einer-version-ohne-pause).

## Diagramme

Die Diagramme in `docs/diagrams/*.html` sind in sich geschlossene HTML-Dateien
(Inline-CSS, keine externen Ressourcen, feste Breite 1200 px).
`scripts/render-diagrams.sh` exportiert sie mit Playwright als PNG (dieselben
Dateien, die oben eingebettet sind); HTML und PNG gemeinsam committen.

```bash
bash scripts/render-diagrams.sh
```
