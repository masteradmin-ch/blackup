# Das Symbol neben der Uhr (Tray)

*English: [tray-icon.md](tray-icon.md)*

Das brauchst du, wenn du auf einen Blick sehen willst, ob alles auf gleichem Stand ist, ohne das Fenster zu öffnen. Das Tray ist die Ecke der Leiste mit den kleinen Symbolen, oft neben der Uhr. Das Symbol von blackup dort heisst hier Tray-Symbol.

Einen Film gibt es hier nicht, weil jeder Desktop seine Leiste anders zeichnet.

Das Symbol ist das b aus dem Logo von blackup mit einem kleinen Balken daneben. Die Farbe dieses Balkens zeigt, wie es steht:

| Farbe | Bedeutung |
|---|---|
| grün | alles in Ordnung |
| blau | Dateien werden übertragen, oder die Synchronisation läuft nach einer Pause wieder an |
| orange | etwas braucht dich; öffne das Fenster, dann siehst du, was |
| grau | pausiert, oder blackup läuft nicht |

## Im Menü

1. Klicke auf das Symbol. Auf manchen Desktops ist es die rechte Maustaste.
2. Die erste Zeile sagt in Worten, wie es steht, zum Beispiel "Alles in Ordnung".
3. Wähle, was du tun willst:

| Eintrag | Was er tut |
|---|---|
| "blackup öffnen" | öffnet das Fenster mit [der Übersicht](overview.de.md) |
| "Pools" | listet deine Pools mit ihrem Stand; ein Klick öffnet die Seite des Pools |
| "Pausieren" | hält die Synchronisation eine Weile an, siehe [Pause](pause.de.md) |
| "Fortsetzen" | beendet die Pause; nur während einer Pause da |
| "blackup starten" | nur da, wenn blackup nicht läuft |
| "Beenden" | schliesst das Fenster und entfernt das Symbol |

**"Beenden" hält die Synchronisation nicht an.** Es beendet nur das Fenster und das Symbol. Der Teil im Hintergrund arbeitet weiter. Willst du die Synchronisation anhalten, wähle "Pausieren".

Schliesst du das Fenster mit dem X, bleibt das Symbol da.

## Benachrichtigungen

blackup zeigt auf dem Desktop eine Nachricht, wenn dich etwas Neues braucht: ein Alarm oder eine Datei mit zwei Versionen. Jede erscheint einmal. Auch eine neue Version von blackup wird einmal gemeldet. Die Nachrichten zu Alarmen und Dateien kannst du ausschalten: [Einstellungen dieses Geräts](device-settings.de.md).

## Mit dem Computer starten

Das Symbol kommt bei der Anmeldung von selbst. Ändern kannst du das im Fenster: "Einstellungen", dann "Beim Anmelden starten, ohne das Fenster zu öffnen". Deine Dateien werden auch ohne das Symbol synchronisiert.

## Auf der Kommandozeile

Dort gibt es kein Symbol. `blackup status` sagt dasselbe, siehe [Die Übersicht](overview.de.md).

## Was schiefgehen kann

- **Kein Symbol unter GNOME** (dem Standard-Desktop zum Beispiel von Fedora und Debian). GNOME zeigt solche Symbole nur mit der Erweiterung "AppIndicator and KStatusNotifierItem Support". KDE Plasma und XFCE brauchen nichts weiter. Ohne das Symbol öffnest du blackup über das Menü deines Desktops.
- **Das Symbol ist grau, obwohl du nicht pausiert hast.** blackup läuft nicht. Wähle im Menü "blackup starten".
- **Das Symbol bleibt grau, obwohl blackup läuft.** Siehe [Symbol neben der Uhr und Fenster](tray-and-window.de.md).
