# config.json und Umgebung

*English: [configuration.md](configuration.md)*

Diese Seite brauchst du nur in besonderen Fällen, zum Beispiel wenn der Port 22000 belegt ist oder Syncthing an einem ungewöhnlichen Ort liegt. blackup läuft ohne jede Konfiguration, und die meisten Einstellungen stehen im Fenster: [Einstellungen dieses Geräts](device-settings.de.md).

## Eine Einstellung in der Datei ändern

Die Einstellungen stehen in der Textdatei `~/.config/blackup/config.json`. Vielleicht gibt es sie noch nicht. Dann gelten überall die Standardwerte, und du legst sie an.

1. Halte blackup an. Sonst überschreibt es deine Änderung vielleicht:

   ```bash
   systemctl --user stop blackup
   ```

2. Öffne die Datei in einem Editor, zum Beispiel mit `nano ~/.config/blackup/config.json`, und ändere sie. Lass stehen, was schon da ist. Ein Beispiel:

   ```json
   {
     "device_name": "laptop",
     "syncthing_path": "/home/you/programs/syncthing",
     "default_pool_dir": "/home/you/sync"
   }
   ```

3. Starte blackup wieder und prüfe es:

   ```bash
   systemctl --user start blackup
   blackup status
   ```

Zwischen zwei Einträgen steht ein Komma, nach dem letzten keines. Fehlt eine Einstellung, gilt ihr Standardwert. Ordner brauchen den ganzen Pfad: Schreibe `/home/you/sync`, nicht `~/sync`.

## Einstellungen

| Name | Standard | Bedeutung |
|---|---|---|
| `device_name` | Name des Computers | der Name, den die anderen Geräte zeigen; einfacher mit `blackup device name <name>` |
| `syncthing_path` | `syncthing` | das Programm Syncthing, Version 2 oder neuer. Gib den ganzen Pfad an, wenn blackup es nicht findet |
| `listen_addresses` | `["default"]` | wo dieses Gerät auf Verbindungen wartet. Standard ist der Port 22000, dazu Vermittlungsserver (Relays) |
| `announce_addresses` | keine | feste Adressen, die dieses Gerät den anderen mitteilt; einfacher mit `blackup device addresses set …` |
| `peer_addresses` | keine | zu einer Geräte-ID die einzigen Adressen, unter denen dieses Gerät gesucht wird, zum Beispiel `{"<device-id>": ["tcp://203.0.113.5:22000"]}` |
| `disable_global_discovery` | `false` | mit `true`: die öffentlichen Server des Syncthing-Projekts nicht fragen, wo die anderen Geräte sind |
| `disable_local_discovery` | `false` | mit `true`: im lokalen Netz keine Geräte suchen und dieses dort nicht bekannt geben |
| `disable_relays` | `false` | mit `true`: nie über Relay-Server verbinden |
| `disable_nat` | `false` | mit `true`: den Router nicht bitten, einen Port zu öffnen |
| `default_pool_dir` | `~/blackup` | wohin ein Pool kommt, wenn du ohne Angabe eines Ordners beitrittst |
| `restore_dir` | `~/blackup-restore` | wohin `blackup pool restore` Dateien legt, wenn du nichts angibst |
| `borg_path` | `borg` | das Programm borg für Backups, normalerweise nur auf dem Hub nötig |
| `ssh_path` | `ssh` | das Programm ssh für Backups und für Anfragen an den Hub |
| `update_check` | `true` | einmal am Tag nach einer neuen Version suchen; einfacher mit `blackup update --auto-check on\|off` |

### Ein anderer Port

Ist der Port 22000 belegt, zum Beispiel durch dein eigenes Syncthing, stellst du so den Port 22100 ein. Der letzte Teil erhält die Verbindung über Relay-Server:

```json
{
  "listen_addresses": ["tcp://:22100", "quic://:22100", "dynamic+https://relays.syncthing.net/endpoint"]
}
```

### Zeiten

Diese Einstellungen gibt es für die Tests von blackup. Lass sie stehen, ausser du weisst genau, warum du sie änderst. Alle Werte sind Sekunden.

| Name | Standard | Bedeutung |
|---|---|---|
| `reconcile_interval_s` | 30 | wie oft blackup seine Pools mit Syncthing abgleicht |
| `fs_watcher_delay_s` | 10 | wie lange Syncthing nach einer Änderung wartet, bevor es den Ordner ansieht |
| `reconnect_interval_s` | von Syncthing | wie oft eine verlorene Verbindung neu versucht wird |
| `join_probe_timeout_s` | 60 | wie lange ein Gerät auf den Code eines Geräts wartet, das beitreten will |
| `join_ban_s` | 600 | wie lange ein Gerät mit falschem Code gesperrt ist |
| `join_reject_after_s` | 120 | nach dieser Zeit ohne Aufnahme gilt ein Beitritt als abgelehnt |
| `leave_notify_timeout_s` | 604800 (7 Tage) | wie lange ein Gerät beim Verlassen wartet, bis ein anderes davon weiss |
| `removal_notice_s` | 604800 (7 Tage) | wie lange eine unbestätigte Entfernung vorläufig bleibt |
| `stats_interval_s` | 60 | wie oft der Datenverkehr gemessen wird |
| `backup_tick_s` | 60 | wie oft blackup prüft, ob ein Backup fällig ist |
| `notify_tick_s` | 60 | wie oft Alarme geprüft und verschickt werden |

## Umgebungsvariablen

Das sind Werte, die ein Programm beim Start mitbekommt.

| Name | Wirkung |
|---|---|
| `BLACKUP_HOME` | legt alles, was zu blackup gehört, in einen einzigen Ordner, für Tests oder ein zweites, unabhängiges blackup |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME` | verschieben `~/.config` und `~/.local/state`; ohne Wirkung, wenn `BLACKUP_HOME` gesetzt ist |
| `XDG_RUNTIME_DIR` | der Ordner mit der Datei `blackup.sock`, über die Fenster und Kommandozeile mit blackup sprechen |
| `BLACKUP_LOG_LEVEL=debug` | mehr Einzelheiten im Log |

Fenster, Kommandozeile und das Programm im Hintergrund müssen alle dasselbe `BLACKUP_HOME` sehen. Sonst liest du "blackup daemon is not running", obwohl es läuft. Wie blackup die Datei `blackup.sock` genau sucht: [Umgebungsvariablen](../operation.de.md#33-umgebungsvariablen). Welche Datei wo liegt: [Dateien und Ordner](files-and-folders.de.md).

Um eine Variable für das Programm im Hintergrund zu setzen, führe `systemctl --user edit blackup` aus, füge diese Zeilen ein, speichere und führe dann `systemctl --user restart blackup` aus:

```ini
[Service]
Environment=BLACKUP_LOG_LEVEL=debug
```

## Was schiefgehen kann

- **blackup startet nicht mehr.** Schau dir den Grund an: `journalctl --user -u blackup -n 20`. `unknown field` heisst, dass ein Name falsch geschrieben ist. `invalid character` heisst, dass ein Komma oder ein Anführungszeichen fehlt oder zu viel ist. `must be an absolute path` heisst, dass ein Ordner mit `~` beginnt.
- **Deine Änderung ist weg.** blackup lief, während du die Datei geändert hast. Halte es vorher an.
- **Syncthing wird nicht gefunden, obwohl es installiert ist.** Im Hintergrund sucht blackup in weniger Ordnern als dein Terminal. Trage den ganzen Pfad als `syncthing_path` ein. `which syncthing` gibt ihn aus.
- **Du hast kein systemd.** Dann geht `systemctl` nicht. Halte blackup so an und starte es so, wie es unter [Andere Wege der Installation](other-ways-to-install.de.md#ohne-systemd) steht.
