# Dateien, die nicht synchronisiert werden

*English: [ignored-files.md](ignored-files.md)*

Das brauchst du, wenn einige Dateien in einem Pool nicht auf die anderen Geräte sollen oder wenn eine Datei nicht ankommt und du dich fragst, warum.

Jeder Pool hat eine Ignorierliste. Was darauf passt, bleibt, wo es ist: Es wird weder gesendet noch empfangen. Die Liste gilt für **alle Geräte** des Pools. Änderst du sie auf einem, übernehmen die anderen sie.

> **Vorsicht: Wenn du auf einem Gerät einen Ordner löschst, umbenennst oder verschiebst, werden auf den anderen Geräten die ignorierten Dateien darin gelöscht. Es bleibt keine Version davon.** Sie lassen sich nicht zurückholen. [Was das für dich heisst](#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst)

[Film: Dateien vom Pool ausnehmen](https://blackup.app/films/de/ignore.mp4)

Im Film wird im Pool der Reiter "Einstellungen" geöffnet. Unter "Ignorierte Dateien" kommt die Zeile `*.tmp` dazu. Nach "Ignorierliste speichern" sagt das Fenster "Ignorierliste gespeichert."

## Die Liste, mit der jeder neue Pool beginnt

**Schau sie an, bevor du Fotos oder Unterlagen teilst.** Ein Ordner mit einem dieser Namen wird ohne Meldung ausgelassen, egal wo er im Pool liegt:

| Namen | Was das meistens ist |
|---|---|
| `build`, `dist`, `target`, `.next` | Ergebnisse, die ein Entwicklerprogramm neu erzeugen kann |
| `node_modules`, `.venv`, `venv`, `.gradle` | heruntergeladene Teile von Softwareprojekten |
| `.cache`, `__pycache__`, `.pytest_cache`, `.mypy_cache`, `.ruff_cache` | Zwischenspeicher |
| `.DS_Store`, `Thumbs.db`, `*.swp` | kleine Hilfsdateien von macOS, Windows und einem Editor |

Hast du selbst einen Ordner namens `build`, zum Beispiel mit Fotos vom Hausbau? Dann lösche die Zeile `(?d)build` aus der Liste, oder benenne den Ordner um.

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

- Auf dem Desktop wird `House` gelöscht, **samt `build` und allem, was darin ist**.
- Die synchronisierten Dateien aus `House` bleiben auf dem Desktop als frühere Versionen erhalten. **Die Dateien aus `build` nicht.** Sie sind endgültig weg.
- Eine Warnung gibt es nicht, weder auf dem Laptop noch auf dem Desktop.

Dasselbe passiert, wenn du `House` auf dem Laptop **umbenennst oder verschiebst**. Für den Desktop heisst das: den alten Ordner löschen, einen neuen anlegen. Die synchronisierten Dateien ziehen mit um, `build` ist weg.

Bewahre also nichts Wichtiges in einer ignorierten Datei oder einem ignorierten Ordner auf, wenn sie in einem synchronisierten Ordner liegen. Lass sie entweder synchronisieren, oder lege sie ausserhalb des Pools ab.

Der Grund ist das `(?d)` vor einer Zeile. Es erlaubt blackup, ignorierte Dateien zu löschen, wenn sie beim Entfernen eines Ordners im Weg sind. Die Zeilen, mit denen ein neuer Pool beginnt, haben es, und `blackup pool ignores … add` setzt es auch vor deine. Was du im Fenster oder mit `edit` eintippst, wird genau so gespeichert, wie du es schreibst.

**Ohne `(?d)` bleiben die ignorierten Dateien da.** Willst du deine Ordner namens `build` schützen, ändere die Zeile `(?d)build` in `build`. Der Preis dafür: Wird `House` auf dem Laptop gelöscht, bleibt der Ordner mit `build` darin auf dem Desktop stehen, und der Desktop gilt als nicht aktuell, bis du `build` dort selbst wegräumst oder löschst.

## Auf der Kommandozeile

```bash
blackup pool ignores Projects                        # die Liste zeigen
blackup pool ignores Projects add '*.tmp' /export
blackup pool ignores Projects remove build
blackup pool ignores Projects edit                   # die ganze Liste in einem Editor ändern
```

Setze Muster mit `*` oder `!` in einfache Anführungszeichen, sonst verändert das Terminal sie. `add` hängt neue Zeilen unten an. Eine Ausnahme mit `!` muss weiter oben stehen, nimm dafür `edit`. `edit` öffnet das Programm, das in der Variable `VISUAL` oder `EDITOR` steht, sonst `vi`, und das ist für Anfänger schwierig. So öffnest du den einfachen Editor nano: `EDITOR=nano blackup pool ignores Projects edit`. Zeilen, die mit `#` beginnen, fallen dort weg.

## Was schiefgehen kann

- **Eine Datei kommt nicht an.** Schau, ob ihr Name oder der Name eines Ordners darüber auf der Liste steht.
- **Du fügst ein Muster hinzu, aber die Datei ist immer noch auf dem anderen Gerät.** Ein Muster löscht nichts. Die Datei bleibt überall, wo sie schon ist, und ab jetzt hat jedes Gerät seine eigene. Lösche sie von Hand, wo du sie nicht willst.
- **"Diese Liste wurde anderswo geändert, während du geschrieben hast."** Ein anderes Gerät hat die Liste geändert. Klicke auf "Diese Liste übernehmen", oder speichere noch einmal, dann ersetzt deine sie.
- **Eine Ausnahme wirkt nicht.** Die Zeile mit `!` steht zu weit unten.
