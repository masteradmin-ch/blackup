# Dateien, die nicht synchronisiert werden

*English: [ignored-files.md](ignored-files.md)*

Das brauchst du, wenn einige Dateien in einem Pool nicht auf die anderen Geräte sollen oder wenn eine Datei nicht ankommt und du dich fragst, warum.

Jeder Pool hat eine Ignorierliste. Was darauf passt, bleibt, wo es ist: Es wird weder gesendet noch empfangen. Die Liste gilt für **alle Geräte** des Pools. Änderst du sie auf einem, übernehmen die anderen sie.

> **Vorsicht: Ignorierte Dateien gibt es nur auf ihrem eigenen Gerät.** Wenn du auf einem Gerät einen Ordner löschst, umbenennst oder verschiebst, bewahren die anderen Geräte die ignorierten Dateien darin eine Zeit lang auf, normalerweise 7 Tage, und löschen sie dann. [Was das für dich heisst](#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst)

[Film: Dateien vom Pool ausnehmen](https://blackup.app/films/de/ignore.mp4)

Im Film wird im Pool der Reiter "Einstellungen" geöffnet. Unter "Ignorierte Dateien" kommt die Zeile `*.tmp` dazu. Nach "Ignorierliste speichern" sagt das Fenster "Ignorierliste gespeichert."

## Die Liste, mit der jeder neue Pool beginnt

Eine Datei oder ein Ordner mit einem dieser Namen wird ohne Meldung ausgelassen, egal wo im Pool:

| Namen | Was das meistens ist |
|---|---|
| `node_modules`, `.venv`, `venv`, `.gradle` | heruntergeladene Teile von Softwareprojekten |
| `.next`, `.cache`, `__pycache__`, `.pytest_cache`, `.mypy_cache`, `.ruff_cache` | Ergebnisse und Zwischenspeicher, die ein Programm neu anlegt |
| `.DS_Store`, `Thumbs.db`, `*.swp` | kleine Hilfsdateien von macOS, Windows und einem Editor |

Enthält der Ordner Softwareprojekte? Dann setze beim Anlegen des Pools das Häkchen bei "Dieser Ordner enthält Softwareprojekte", oder hänge auf der Kommandozeile `--software` an. Dann stehen auch `build`, `dist` und `target` auf der Liste: Ergebnisse, die ein Entwicklerprogramm neu erzeugen kann.

**Ein Pool, der mit Version 0.8.0 oder älter angelegt wurde, behält seine Liste, und `build`, `dist` und `target` stehen darauf, ausser jemand hat sie gelöscht.** Hast du darin selbst einen Ordner, der so heisst, zum Beispiel `build` mit Fotos vom Hausbau? Dann lösche die Zeile `build` aus der Liste, oder benenne den Ordner um.

## Im Fenster

1. Öffne den Pool und wähle den Reiter "Einstellungen".
2. Unter "Ignorierte Dateien" steht ein Muster pro Zeile. Füge eine Zeile hinzu oder lösche eine.
3. Klicke auf "Ignorierliste speichern".

Löschst du eine Zeile, werden die bisher ausgelassenen Dateien ab dann synchronisiert.

## Was du schreiben kannst

| Zeile | Lässt aus |
|---|---|
| `export` | jede Datei und jeden Ordner mit diesem Namen, egal wo |
| `*.tmp` | alles, was auf `.tmp` endet |
| `/export` | nur `export` direkt im Ordner des Pools |
| `/Videos/raw` | nur diesen einen Ordner |
| `!important.tmp` | nichts: Diese Datei wird trotz einer späteren Zeile wie `*.tmp` synchronisiert |
| `// Text` | nichts: eine Notiz für dich |

Es entscheidet die erste Zeile, die passt. Eine Ausnahme mit `!` muss also **über** der Zeile stehen, von der sie ausnimmt.

## Wenn du einen Ordner mit ignorierten Dateien löschst

Ein Beispiel: Der Ordner `House` wird synchronisiert. Auf dem Desktop liegt darin auch der ignorierte Ordner `build` mit eigenen Dateien von dir. Es gibt sie nur dort. Jetzt löschst du `House` auf dem Laptop.

- Auf dem Desktop verschwindet `House` ebenfalls, nach etwa einer Minute. Es kann bis zu etwa einer Stunde dauern, wenn sich einige Dateien dieses Pools schon länger nicht synchronisieren lassen.
- Die synchronisierten Dateien aus `House` bleiben auf dem Desktop als [frühere Versionen](where-versions-come-from.de.md) erhalten.
- Die Dateien aus `build` werden **auf dem Desktop beiseitegelegt**. Ein Hinweis unter "Meldungen" sagt auf dem Desktop, wo sie sind und bis wann.

Dasselbe passiert, wenn du `House` auf dem Laptop **umbenennst oder verschiebst**. Für den Desktop heisst das: den alten Ordner löschen, einen neuen anlegen. Die synchronisierten Dateien ziehen mit um, `build` wird beiseitegelegt.

Ist ein Gerät pausiert, macht es das alles, sobald du fortsetzt.

### Wo die Dateien sind und wie lange

Sie bleiben auf demselben Gerät, im versteckten Ordner `.stversions` des Pools. Ein Beispiel:

```
/home/you/Documents/.stversions/.blackup-ignored/20261231-115229/House/build
```

Die Zahl ist das Datum und die Uhrzeit in UTC, sie kann also einige Stunden von deiner Uhr abweichen. Danach kommt der alte Pfad. Passiert das später noch einmal, liegen mehrere solche Ordner nebeneinander. Der Hinweis nennt nur den neuesten. Betrifft es innerhalb von 24 Stunden wieder denselben Ordner, ändert sich der Hinweis, aber du bekommst keine neue Meldung.

Sie bleiben so viele Tage, wie auf diesem Gerät im Reiter "Einstellungen" des Pools bei "Lokale Versionen behalten (Tage)" steht: 7, wenn du nichts geändert hast, und auch 7, wenn dort 0 steht. Dann löscht blackup sie endgültig. Unter "Frühere Versionen" stehen sie nicht, sie werden nicht synchronisiert und sind in keinem Backup. [Verlässt dieses Gerät den Pool](pool-devices.de.md#einen-pool-verlassen), bleiben die Dateien dauerhaft liegen und der Hinweis verschwindet: Hole sie dann zurück oder lösche sie selbst.

### Die Dateien zurückholen

1. Klicke auf dem Gerät, das den Hinweis zeigt, auf "Ordner öffnen". Auf der Kommandozeile zeigt `blackup notify status` den Pfad. Ist er sehr lang oder enthält er ungewöhnliche Zeichen, steht er dort nicht genau: `blackup notify status --json` zeigt ihn unverändert, hinter `"folder"`. Suchst du den Ordner selbst: Er ist versteckt, und in vielen Dateimanagern macht Strg+H ihn sichtbar.
2. Kopiere, was du brauchst, dorthin, wo du es haben willst, zum Beispiel in den umbenannten Ordner.

**Sagt der Hinweis, dass sie auf dem Hub aufbewahrt werden?** Dann sind die Dateien auf dem Hub und nicht auf deinem Gerät, und "Ordner öffnen" wird nicht angeboten. Hole sie vor dem Datum im Hinweis herüber, zum Beispiel mit `scp -r blackup@hub.example.org:'<Pfad aus dem Hinweis>' ~/gerettet`. Kannst du dich dort nicht anmelden, frag die Person, die den Hub betreut.

Endet ein Name auf `.kept`? Das hängt blackup an Namen, die wie eine frühere Version aussehen, zum Beispiel `a~20261231-115229.txt`. Sonst würde Syncthing die Datei dort löschen. Nimm beim Zurückkopieren jedes `.kept` am Ende weg.

### Was weiterhin endgültig gelöscht wird

- **Was in `node_modules` und unter den anderen Namen aus der Tabelle oben liegt.** Diese Zeilen hat blackup auf die Liste gesetzt, und es hält ihren Inhalt für Wegwerfdateien. Eine Zeile mit einem dieser Namen, die du selbst eingetippt hast, behandelt es vielleicht gleich. Bewahrst du unter einem solchen Namen etwas Eigenes auf, lösche also die Zeile, speichere die Liste, tippe die Zeile neu ein und speichere noch einmal. Mach beides direkt nacheinander: Dazwischen werden diese Dateien synchronisiert, und was auf den anderen Geräten ankommt, bleibt dort.
- **Ignorierte Dateien auf einem Gerät mit Version 0.8.0 oder älter.** Jedes Gerät schützt nur seine eigenen Dateien. [Aktualisiere](updates.de.md) alle.
- **Ignorierte Dateien auf dem Gerät, auf dem du den Ordner selbst löschst.** Dort bewahrt blackup nichts auf. Höchstens liegen sie im Papierkorb deines Dateimanagers.

Bewahre also nichts Wichtiges in einer ignorierten Datei oder einem ignorierten Ordner auf, wenn sie in einem synchronisierten Ordner liegen. Lass sie entweder synchronisieren, oder lege sie ausserhalb des Pools ab.

Vielleicht kennst du aus älteren Versionen das `(?d)` vor den Zeilen. blackup zeigt es nicht mehr, und du musst es nicht eintippen.

## Auf der Kommandozeile

```bash
blackup pool ignores Projects                        # die Liste zeigen
blackup pool ignores Projects add '*.tmp' /export
blackup pool ignores Projects remove '*.tmp'
blackup pool ignores Projects edit                   # die ganze Liste in einem Editor ändern
```

Setze Muster mit `*` oder `!` in einfache Anführungszeichen, sonst verändert das Terminal sie. `add` hängt neue Zeilen unten an. Eine Ausnahme mit `!` muss weiter oben stehen, nimm dafür `edit`. `edit` öffnet das Programm, das in der Variable `VISUAL` oder `EDITOR` steht, sonst `vi`, und das ist für Anfänger schwierig. So öffnest du den einfachen Editor nano: `EDITOR=nano blackup pool ignores Projects edit`. Die beiden Zeilen ganz oben, die mit `#` beginnen, sind von blackup und werden nicht gespeichert. Eigene Notizen beginnst du mit `//`.

## Was schiefgehen kann

- **Eine Datei kommt nicht an.** Schau, ob ihr Name oder der Name eines Ordners darüber auf der Liste steht.
- **Du fügst ein Muster hinzu, aber die Datei ist immer noch auf dem anderen Gerät.** Ein Muster löscht nichts. Die Datei bleibt überall, wo sie schon ist, und ab jetzt hat jedes Gerät seine eigene. Lösche sie von Hand, wo du sie nicht willst.
- **"Diese Liste wurde anderswo geändert, während du geschrieben hast."** Ein anderes Gerät hat die Liste geändert. Klicke auf "Diese Liste übernehmen", oder speichere noch einmal, dann ersetzt deine sie.
- **Ein Ordner wurde auf einem Gerät gelöscht, bleibt aber auf einem anderen.** blackup konnte die ignorierten Dateien darin nicht beiseitelegen. Siehe [Ein gelöschter Ordner bleibt stehen](states-and-messages.de.md#ein-gelöschter-ordner-bleibt-stehen).
- **Eine Ausnahme wirkt nicht.** Die Zeile mit `!` steht zu weit unten.
