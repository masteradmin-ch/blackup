# Befehle

*English: [commands.md](commands.md)*

Diese Seite brauchst du, um einen Befehl nachzuschlagen. Willst du etwas Schritt für Schritt tun, nimm die Seite zu dieser Aufgabe.

Alles hier geht im Terminal. `blackup <command> --help` zeigt alle Optionen eines Befehls (auf Englisch), und jeder Befehl kennt `--json` für eine Ausgabe, die Programme lesen können. Was in `<…>` steht, ersetzt du, was in `[…]` steht, darfst du weglassen, und `|` heisst "oder".

| Befehl | Wirkung |
|---|---|
| `blackup status` | Dienst, Syncthing und alle Pools |
| `blackup pause [--for 1h\|--until 18:00]` / `resume` | Synchronisieren auf diesem Gerät eine Weile anhalten ([Details](../operation.de.md#6-pausieren)) |
| `blackup pool list` / `show <pool>` | Übersicht / Details samt Mitgliedern |
| `blackup pool create <name> --path <folder> [--software]` | Pool erstellen, Code ausgeben (`--software`: Ordner namens `build`, `dist` und `target` nicht synchronisieren) |
| `blackup pool join <code>\|- [--path <folder>] [--name <n>]` | einem Pool beitreten (`-`: Code von der Standardeingabe; Standardordner `~/blackup/<pool>`; `--name`: anderer lokaler Name) |
| `blackup pool invite <pool>` | aktuellen Code anzeigen |
| `blackup pool open` / `close <pool>` | Beitritt erlauben / sperren |
| `blackup pool leave <pool> [--yes]` | austreten (die Dateien bleiben); fragt im Terminal nach, `--yes` überspringt die Frage |
| `blackup pool remove <pool> <device> [--yes]` | ein Gerät entfernen, der Code wird erneuert; fragt im Terminal nach, `--yes` überspringt die Frage |
| `blackup pool conflicts <pool>` | auf zwei Geräten zugleich geänderte Dateien; `… resolve` geht sie durch |
| `blackup pool ignores <pool>` | die [Ignorierliste](ignored-files.de.md): was nicht synchronisiert wird |
| `blackup pool ignores <pool> add <pattern>…` / `remove <pattern>…` / `edit` | sie ändern; `edit` öffnet die ganze Liste in `$VISUAL` oder `$EDITOR`, sonst in `vi` |
| `blackup pool set <pool> --keep-versions <duration>\|off` | wie lange dieses Gerät ersetzte und gelöschte Dateien behält (Standard 7 Tage, z. B. `14d`, `36h`) |
| `blackup pool pending <pool> [--device <device>] [--limit <n>\|--all]` | Dateien, die diesem oder einem anderen Gerät noch fehlen (100, wenn du nichts anderes sagst) |
| `blackup pool history <pool> [--since …] [--device …] [--path …] [--limit <n>]` | wer was geändert hat (jedes Gerät zeichnet selbst auf, 30 Tage; zeigt 50 Einträge, `--limit 0` alle) |
| `blackup stats` / `blackup pool stats <pool>` | Transferstatistik pro Peer / Änderungen und Sync-Stand pro Pool |
| `blackup pool events <pool> [--limit <n>]` | wer beitrat, ging oder entfernt wurde, und geänderte Einstellungen (zeigt 50 Einträge, `--limit 0` alle; nie den Einladungscode) |
| `blackup device name [<name>]` | Gerätenamen anzeigen/setzen |
| `blackup device addresses [set <addr>...\|clear]` | feste Adressen dieses Geräts (z. B. für einen Hub) |
| `blackup update [--yes]` | die neueste Version installieren und den Daemon neu starten; bei einem Fehler geht es von selbst zurück |
| `blackup update --check \| --auto-check on\|off` | nach einer neuen Version suchen oder die tägliche Suche schalten |
| `blackup device git-settings [--apply]` | die Git-Einstellungen zeigen oder setzen, die synchronisierte Repositories brauchen |
| `blackup pool versions <pool> <path>` | frühere Versionen einer Datei / Stände eines Ordners (auch gelöschte) |
| `blackup pool browse <pool> [folder] [--at <time>] [--search <text>]` | einen Pool durchsehen, auch wie er früher war, mit dem Gelöschten |
| `blackup pool restore <pool> <path>... (--at <time>\|--version <id>) [--to <folder>\|--in-place\|--beside] [--dry-run]` | einen früheren Stand zurückholen (Standard: neuer Ordner unter `~/blackup-restore`; `--beside`: eine Kopie neben dem Original; `--dry-run`: nur zeigen, was passieren würde) |
| `blackup backup init\|enable\|disable\|set\|status\|run\|log\|env\|reindex …` | Sicherung mit borg auf diesem Gerät (normalerweise nur auf dem Hub) |
| `blackup backup status\|set <pool> --via-hub …` | auf einem Client: die Backup-Einstellungen des Hubs für die Pools dieses Geräts anzeigen oder ändern, sofern der Hub es erlaubt |
| `blackup backup remote-settings allow\|deny\|status` | auf dem Hub: Pool-Mitgliedern erlauben, die Backup-Einstellungen ihrer Pools innerhalb von Grenzen zu ändern |
| `blackup backup remote set <hub>` / `show` / `clear` | einen Hub nach Versionen, Wiederherstellungen und Alarmen fragen |
| `blackup notify set\|enable\|disable\|test\|status\|history\|ack\|stale …` | Alarme und Kanäle (ntfy, Mail, Uptime Kuma) |
| `blackup completion bash\|zsh\|fish\|powershell` | ein Skript für die Shell-Vervollständigung ausgeben (Einrichtung: [Tabulatortaste](other-ways-to-install.de.md#befehle-mit-der-tabulatortaste-ergänzen)) |
| `blackup version` | Version des Binaries |
| `blackup daemon` | den Hintergrunddienst im Vordergrund ausführen (normalerweise macht das systemd) |

## Wie du einen Pool angibst

`<pool>` ist der Name, die ID oder der Anfang der ID (mindestens 4 Zeichen). Passt mehreres, gewinnt die genaue ID, dann der Name.

Darum kann ein neuer Pool keinen Namen haben, der wie eine Pool-ID aussieht: 16 Zeichen, nur a bis z und 2 bis 7. Hat der Pool, dem du beitrittst, einen solchen Namen, wähle mit `--name` einen anderen. Ein Pool, der schon so heisst, behält seinen Namen und geht wie bisher. Nur wenn sein Name die ID eines anderen Pools auf diesem Gerät ist, meint der Name diesen anderen. Nimm dann seine eigene ID. Du findest sie mit `blackup pool list --json` oder im Fenster auf der Seite des Pools.

## Was nur eines von beiden kann

Fenster und Kommandozeile können meistens dasselbe. Das sind die wichtigsten Ausnahmen:

- **Nur auf der Kommandozeile:** Backups eines Pools ein- oder ausschalten, ein Backup starten, frühere Läufe ansehen (`backup enable`, `disable`, `run`, `log`), anderen erlauben, Backup-Einstellungen zu ändern (`backup remote-settings`), einen Hinweis für ein lange nicht gesehenes Gerät setzen (`notify stale`).
- **Nur im Fenster:** Sprache, Farben, die Symbole der Geräte, der Start des Symbols neben der Uhr (Tray), Benachrichtigungen auf dem Desktop.

Backups, Meldungen und Versionen mit allen Optionen: [Sicherung und Wiederherstellen](../backup.de.md).
