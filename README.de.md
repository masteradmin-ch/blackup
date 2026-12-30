# blackup

> **Hinweis:** Dies ist die deutsche Übersetzung von [README.md](README.md).
> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.

blackup hält Ordner auf deinen eigenen Linux-Geräten auf gleichem Stand. Die
Dateien gehen direkt und verschlüsselt von Gerät zu Gerät, und keine Cloud
speichert sie. Du bedienst es mit einem Fenster und einem Symbol neben der
Uhr (Tray) oder auf der Kommandozeile.

- **Pools:** Mach einen Ordner zum Pool, und deine anderen Geräte treten mit
  einem Einladungscode bei. Jedes Gerät wählt selbst, wo der Ordner liegt.
- **Nichts wird still überschrieben:** Ändern zwei Geräte dieselbe Datei,
  bleiben beide Versionen, und du wählst.
- **Frühere Versionen:** Hol geänderte und gelöschte Dateien zurück.
- **Ein Hub, wenn du willst:** Ein kleiner Server, der immer läuft, verbindet
  Geräte, die nie gleichzeitig an sind, macht verschlüsselte Backups mit
  [borg](https://www.borgbackup.org) und meldet Probleme per E-Mail, aufs
  Handy (ntfy) oder an Uptime Kuma.

![Die Übersicht: Eine Datei braucht eine Entscheidung, darunter die Tabelle mit Pools und Geräten](docs/screenshots/overview.png)

**Die Anleitung mit kurzen Filmen: [blackup.app](https://blackup.app/de/)**

## Installieren

Du brauchst Linux auf einem 64-Bit-PC (x86_64) mit systemd, `curl` und
[Syncthing](https://syncthing.net) 2 oder neuer, das die Dateien überträgt.
Fedora: `sudo dnf install syncthing`. Debian 13 und Ubuntu 24.04 haben Version 1,
und die ist zu alt: [So kommst du zu Version 2](docs/guide/install.de.md#1-syncthing-2-installieren).

```bash
syncthing --version                # muss v2 zeigen
curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh
bash install.sh                    # ohne das Fenster: bash install.sh --no-gui
blackup status
```

Öffne dann "blackup" im Menü deines Desktops. Schritt für Schritt und mit
Hilfe, wenn etwas schiefgeht: [Installieren](docs/guide/install.de.md).

## Dein erster Pool

Klicke im Fenster auf "Pool anlegen", gib einen Namen und einen Ordner ein und
kopiere den Einladungscode. Klicke auf dem zweiten Gerät auf "Pool beitreten"
und füge ihn ein. Dasselbe auf der Kommandozeile:

```bash
blackup pool create Documents --path ~/Documents   # erstes Gerät, gibt den Code aus
blackup pool join - --path ~/Documents             # zweites Gerät, liest den Code ein
blackup pool close Documents                       # wenn alle Geräte drin sind
```

Wer den Code hat, kann beitreten, solange der Pool offen ist. Verschicke ihn
also privat. Der Beitritt löscht nichts, führt aber beide Ordner zusammen. Ohne
einen Hub, der Backups macht, ist blackup kein Backup. Lies bitte
[Was mit deinen Dateien passiert](docs/guide/your-files.de.md), bevor du Wichtiges teilst.

## Dokumentation

| Du willst | Lies |
|---|---|
| anfangen | [In fünf Wörtern](docs/guide/how-it-works.de.md) → [Installieren](docs/guide/install.de.md) → [Dein erster Pool](docs/guide/first-pool.de.md) → [Ein zweites Gerät](docs/guide/second-device.de.md) |
| es jeden Tag benutzen | [Übersicht](docs/guide/overview.de.md), [Tray-Symbol](docs/guide/tray-icon.de.md), [Konflikte](docs/guide/conflicts.de.md), [Pause](docs/guide/pause.de.md), [Aktivität](docs/guide/activity.de.md), [ignorierte Dateien](docs/guide/ignored-files.de.md), [Geräte in einem Pool](docs/guide/pool-devices.de.md), [Einstellungen](docs/guide/device-settings.de.md), [Updates](docs/guide/updates.de.md) |
| Dateien zurückholen | [Eine gelöschte Datei finden](docs/guide/deleted-file.de.md), [eine ältere Version](docs/guide/older-version.de.md), [ein früherer Tag](docs/guide/earlier-day.de.md), [alle Einzelheiten](docs/backup.de.md#6-versionen-und-wiederherstellen) |
| einen Hub mit Backups betreiben | [Brauche ich einen Hub?](docs/guide/need-a-hub.de.md) → [Einen Hub einrichten](docs/guide/set-up-a-hub.de.md) → [Backups einschalten](docs/guide/turn-on-backups.de.md) → [Ein Gerät verbinden](docs/guide/connect-to-hub.de.md); vollständig: [Hub](docs/hub.de.md), [Sicherung und Alarme](docs/backup.de.md) |
| ein Problem lösen | [Hier anfangen, wenn etwas nicht stimmt](docs/guide/something-is-wrong.de.md) |
| etwas nachschlagen | [Befehle](docs/guide/commands.de.md), [Dateien und Ordner](docs/guide/files-and-folders.de.md), [das ganze Fenster](docs/gui.de.md), [andere Wege der Installation](docs/guide/other-ways-to-install.de.md), [Konfiguration](docs/guide/configuration.de.md), [Zurückgehen oder deinstallieren](docs/guide/go-back-or-uninstall.de.md), [Betrieb und Fehlersuche](docs/operation.de.md) |
| am Code arbeiten | [Entwicklung](docs/development.de.md), [Architektur](docs/architecture.de.md) |

## Lizenz

[MIT](LICENSE). blackup startet Syncthing und borg als eigenständige Programme;
für sie gelten deren eigene Lizenzen.
