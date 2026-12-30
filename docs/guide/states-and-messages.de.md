# Zustände und Meldungen

*English: [states-and-messages.md](states-and-messages.md)*

Das brauchst du, um ein Wort nachzuschlagen, das blackup zeigt. Stimmt etwas nicht, beginne bei [Hier anfangen, wenn etwas nicht stimmt](something-is-wrong.de.md).

## Die erste Zeile der Übersicht

Das Menü des Symbols neben der Uhr (Tray) zeigt dieselben Worte.

| Fenster | Tray-Symbol | Bedeutung |
|---|---|---|
| "Alles in Ordnung" | grün | Alle Pools sind auf diesem Gerät aktuell. |
| "Überträgt" | blau | Dateien werden gesendet oder empfangen. |
| "Läuft wieder an" | blau | Eine Pause ist vorbei, die Synchronisation kommt zurück. |
| "Eine Sache braucht dich" | orange | Etwas wartet auf dich. Die Liste darunter nennt es. |
| "Pausiert bis …", "Pausiert, bis du fortsetzt" | grau | Du hast die Synchronisation auf diesem Gerät pausiert. |
| "Läuft nicht" | grau | Das Programm im Hintergrund ist nicht da. |

## Zustände eines Geräts in einem Pool

| Fenster | Bedeutung |
|---|---|
| "Aktuell" | Es hat alle Dateien. |
| "3 Dateien fehlen" | Es hat noch nicht alle Dateien. |
| "Offline" | Es ist nicht erreichbar: aus, ohne Netz oder pausiert. |
| "Pausiert" | Dieses Gerät ist pausiert. |
| "Unbekannt" | blackup kennt den Stand gerade nicht. |
| "Nicht in diesem Pool" | Das Gerät ist nur in anderen Pools. |

"Zuletzt aktuell" sagt, wann es das letzte Mal alles hatte.

## Zustände eines Pools

| Fenster | Kommandozeile | Bedeutung |
|---|---|---|
| "Aktuell" | `idle` | Nichts zu tun, alles ist da. |
| "Überträgt (40%)" | `syncing`, `sync-preparing` | Dateien kommen an. |
| | `scanning` | Sucht im Ordner nach Änderungen. |
| | `sync-waiting` | Eben beigetreten, wartet auf die Liste der Dateien. |
| "Tritt bei" | `waiting-for-member` | Wartet auf ein Gerät, das dieses hereinlässt. |
| "Nicht aufgenommen" | Status `rejected` | Dieses Gerät wurde nicht hereingelassen. [Was tun](joining-does-not-finish.de.md) |
| "Ordnerfehler" | `error` | Der Ordner lässt sich nicht benutzen. [Was tun](pool-error.de.md) |
| "Vielleicht entfernt" | `removed (provisional)` | Ein anderes Gerät sagt, dieses sei entfernt worden. [Was tun](pool-error.de.md#vielleicht-entfernt) |
| "Pausiert" | `paused` | Dieses Gerät ist pausiert. |
| "Pausiert, braucht dich" | `paused` | Pausiert, und ausserdem wartet etwas auf dich. |
| "Verlässt" | Status `leaving` | Dieses Gerät verlässt den Pool gerade. |
| "Entfernt" | Status `removed` | Dieses Gerät ist nicht mehr im Pool. Die Dateien bleiben. |
| "Unbekannt" | `unknown` | blackup weiss es nicht, zum Beispiel weil Syncthing nicht läuft. |

"Offen für neue Geräte" und "Geschlossen für neue Geräte" sagen, ob jemand mit einem Einladungscode beitreten kann.

## Zustände eines Backups

| Fenster | Kommandozeile | Bedeutung | Was tun |
|---|---|---|---|
| "Gesichert" | `OK` | Das letzte Backup hat geklappt. | Nichts |
| "Wartet auf das nächste Backup" | `PENDING` | Es gibt Änderungen; das Backup kommt bald. | Nichts |
| "Wird gerade gesichert" | `RUNNING` | Es läuft. | Nichts |
| "Schlägt fehl" | `FAILING` | Es hat nicht geklappt. Der Hub versucht es nach 5 Minuten, 15 Minuten, 1 Stunde und dann jede Stunde wieder. | Lies den Grund: `blackup backup status` auf dem Hub. Oft ist die Storage Box nicht erreichbar oder voll. |
| "Fehler in der Konfiguration" | `CONFIG ERROR` | So kann es nicht gehen: ein falscher Schlüssel, ein fehlender Ort. Der Hub versucht es nicht von selbst wieder. | Behebe die Ursache, dann auf dem Hub `blackup backup run Documents` |
| "Bitte nachsehen" | `SUSPICIOUS` | Der Pool ist plötzlich leer oder viel kleiner. Alte Backups bleiben erhalten. | Fehlen Dateien aus Versehen? [Hol sie zurück](earlier-day.de.md). War es gewollt? Auf dem Hub: `blackup backup run Documents --accept-shrink` |
| "Backup aus" | `DISABLED` | Von diesem Pool wird kein Backup gemacht. | [Backups einschalten](turn-on-backups.de.md) |

## Meldungen

Das sind die Titel der Meldungen, im Fenster unter "Meldungen", per E-Mail und auf dem Handy. Sie sind immer englisch. "Documents" und "home-server" stehen für deine Namen.

| Titel | Was tun |
|---|---|
| "Backup of Documents is failing" | Seit 6 Stunden klappt es nicht. Siehe oben bei "Schlägt fehl". |
| "Backup of Documents has a configuration error" | Siehe oben bei "Fehler in der Konfiguration". |
| "Backup of Documents needs a look" | Siehe oben bei "Bitte nachsehen". |
| "Backup of Documents is stopped: its status file cannot be read or written" | Meist ist die Platte des Hubs voll oder eine Datei beschädigt. Den Grund zeigt `blackup backup status` auf dem Hub. |
| "Backups are off: the backup settings file is invalid" | Die Einstellungen auf dem Hub sind beschädigt. Schau ins Log des Hubs. |
| "Low disk space on home-server" | Schaff dort Platz. |
| "Syncing on laptop has been paused for over 24 hours" | Setze fort, oder lass es, wenn du es so wolltest. |
| "Syncing on laptop has not started again after a pause" | [blackup startet nicht](does-not-start.de.md#nach-einer-pause) |
| "laptop has not been seen for over 3 days" | Ein Hinweis: Schalte es ab und zu ein, oder entferne es aus dem Pool. |
| "Backup settings of Documents changed" | Ein Hinweis: Ein anderes Gerät hat sie geändert. Warst du es nicht, schau nach, welches Gerät es war. |
| "Notifications are off: the notification settings file is invalid" | Richte die Wege neu ein: [Lass dir melden, wenn etwas nicht stimmt](alerts.de.md) |
| "The alarm log cannot be used", "The alarm log could not be read; earlier alarms are not shown" | Prüfe Speicherplatz und Rechte von `~/.local/state/blackup/notify`. |
| "Resolved: …" | Es ist vorbei. |
| "Reminder: …" | Es ist immer noch so, und niemand hat es quittiert. |

"Alarme" brauchen dich. "Hinweise" sind gut zu wissen.
