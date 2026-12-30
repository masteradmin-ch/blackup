# Die Übersicht

*English: [overview.md](overview.md)*

Hier schaust du nach, wenn du wissen willst, ob alles auf gleichem Stand ist, oder wenn das Symbol neben der Uhr (Tray) orange geworden ist.

[Film: Die Übersicht lesen](https://blackup.app/films/de/overview.mp4)

Im Film sagt der Kasten oben "Eine Sache braucht dich": Die Datei `offer.md` wurde auf zwei Geräten geändert. Der Zeiger fährt in der Tabelle darunter über eine Zeile, das ist ein Pool, und über eine Spalte, das ist ein Gerät. "Wählen" führt dann dorthin, wo sich die Sache erledigen lässt.

## Der Kasten oben

Er sagt in einem Satz, wie es steht:

| Da steht | Bedeutung |
|---|---|
| "Alles in Ordnung" | nichts zu tun |
| "Überträgt" | Dateien werden gesendet oder empfangen |
| "Pausiert bis …" | du hast die Synchronisation auf diesem Gerät [pausiert](pause.de.md) |
| "Eine Sache braucht dich" | etwas wartet auf deine Entscheidung |
| "Noch keine Pools." | dieses Gerät ist in keinem Pool: [Dein erster Pool](first-pool.de.md) |
| "blackup läuft nicht" | klicke auf "blackup starten"; hilft das nicht: [blackup startet nicht](does-not-start.de.md) |

Braucht dich etwas, steht es gleich darunter. Der Knopf daneben ("Wählen" oder "Ansehen") führt dorthin, wo du es erledigst. Das kann es sein:

- eine Datei mit zwei Versionen: [Eine Datei, zwei Versionen](conflicts.de.md)
- eine Meldung, dass etwas nicht stimmt, von diesem Gerät oder vom Hub: [Lass dir melden, wenn etwas nicht stimmt](alerts.de.md)
- ein Pool-Ordner mit einem Fehler: [Ein Pool zeigt einen Fehler](pool-error.de.md)
- ein Pool, der dieses Gerät nicht aufgenommen hat: [Der Beitritt wird nicht fertig](joining-does-not-finish.de.md)

Gibt es eine neue Version von blackup, steht über dem Kasten eine Zeile dazu, siehe [Updates](updates.de.md).

## Die Tabelle

Jede Zeile ist ein Pool, jede Spalte ein Gerät. Dieses Gerät kommt zuerst. Wo sie sich treffen, siehst du den Stand:

| Da steht | Bedeutung |
|---|---|
| "Aktuell" | das Gerät hat alle Dateien |
| ein Prozentsatz | das Gerät empfängt noch Dateien |
| "Offline" | das Gerät ist nicht erreichbar; darunter steht, wie viele Dateien ihm fehlen und wann es zuletzt aktuell war, sofern das bekannt ist |
| "Pausiert" | dieses Gerät ist pausiert |
| "Unbekannt" | im Moment weiss man nichts, zum Beispiel weil dieses Gerät pausiert ist |
| – | das Gerät ist nicht in diesem Pool |

Klicke auf den Namen eines Pools, um seine Seite zu öffnen. Dort findest du seine Geräte, Konflikte, Aktivität, früheren Versionen und Einstellungen.

## Einem Gerät ein anderes Symbol geben

blackup rät, ob ein Gerät ein Laptop, ein Desktop oder ein Server ist. Hat es falsch geraten, änderst du das.

[Film: Ein Symbol für ein Gerät wählen](https://blackup.app/films/de/device-icon.mp4)

Im Film wird das Symbol des Desktops angeklickt. Eine kleine Liste geht auf, "Server" wird gewählt, und das Bild wechselt. Danach wird es zurückgestellt.

1. Klicke in der Tabelle auf das Symbol über dem Namen des Geräts.
2. Wähle "Laptop", "Desktop" oder "Server".

Nur dieses Gerät merkt sich die Wahl. Sie ändert nichts ausser dem Bild.

## Auf der Kommandozeile

```bash
blackup status                  # dieses Gerät und alle Pools, Probleme am Schluss
blackup pool show Documents     # ein Pool mit allen seinen Geräten
```

`blackup status` gibt eine Tabelle mit einer Zeile pro Pool aus. Diese Spalten sind am wichtigsten:

| Spalte | Bedeutung |
|---|---|
| `STATUS` | `member` heisst, dass dieses Gerät im Pool ist, `joining`, dass es auf die Aufnahme wartet |
| `STATE` | `idle` heisst, dass nichts zu tun ist, `syncing`, dass Dateien ankommen |
| `ONLINE` | wie viele andere Geräte gerade erreichbar sind |
| `SYNCED` | wie viel vom Pool dieses Gerät hat |
| `UP-TO-DATE` | wie viele der anderen Geräte alles haben; `1/2` heisst eines von zweien |

Ein Symbol wählen kannst du nur im Fenster.

## Was schiefgehen kann

- **Ein Gerät bleibt "Offline", obwohl es an ist.** Läuft dort blackup? Ist es pausiert? Sonst: [Geräte finden sich nicht](devices-do-not-connect.de.md).
- **"Aktuell", aber eine Datei fehlt.** Vielleicht gehört sie zu den [Dateien, die nicht synchronisiert werden](ignored-files.de.md), oder das andere Gerät hat sie noch nicht geschickt: [Was passiert ist, was fehlt](activity.de.md).
- **Ein Prozentsatz bewegt sich nicht.** Schau, was noch aussteht: [Was passiert ist, was fehlt](activity.de.md).
- **"blackup ist älter als dieses Fenster".** Ein Update wurde nur zur Hälfte installiert. Führe das [Installationsskript](install.de.md) noch einmal aus.
