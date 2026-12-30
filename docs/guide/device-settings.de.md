# Einstellungen dieses Geräts

*English: [device-settings.md](device-settings.md)*

Das brauchst du, wenn du den Namen dieses Geräts, die Sprache oder die Farben des Fensters ändern willst oder das, worüber blackup dich benachrichtigt.

Alles steht links unter "Einstellungen". Diese Einstellungen gelten nur für dieses Gerät. Die Einstellungen eines einzelnen Pools findest du auf der Seite des Pools im Reiter "Einstellungen".

## Das Gerät umbenennen

Diesen Namen zeigen die anderen Geräte. Am Anfang ist es der Name des Computers.

[Film: Ein Gerät umbenennen](https://blackup.app/films/de/rename-device.mp4)

Im Film wird `travel-laptop` als neuer Name eingetippt. Nach "Umbenennen" sagt das Fenster "In allen Pools umbenannt."

1. Klicke links auf "Einstellungen".
2. Ändere unter "Dieses Gerät" den "Gerätename".
3. Klicke auf "Umbenennen".

## Sprache und Farben

[Film: Sprache und Farbschema ändern](https://blackup.app/films/de/language-theme.mp4)

Im Film wird "Dunkel" gewählt, und das Fenster wird sofort dunkel. Danach wird die Sprache umgestellt, und alle Texte wechseln mit.

Unter "Darstellung" wählst du:

- "Sprache": "Systemsprache", "English" oder "Deutsch". Auch das Menü des [Symbols neben der Uhr (Tray)](tray-icon.de.md) wechselt. Einige Fehlermeldungen bleiben englisch.
- "Farbschema": "System", "Hell" oder "Dunkel".

Beides gilt sofort.

## Start und Benachrichtigungen

Jeder Schalter wird sofort gespeichert:

- "Beim Anmelden starten, ohne das Fenster zu öffnen": Das Tray-Symbol erscheint von selbst. Deine Dateien werden auch synchronisiert, wenn du das ausschaltest.
- "Bei neuen Alarmen benachrichtigen": eine Nachricht auf dem Desktop, wenn etwas nicht stimmt.
- "Bei neuen Konflikten benachrichtigen": eine Nachricht, wenn eine [Datei zwei Versionen hat](conflicts.de.md).

Meldungen per E-Mail oder aufs Handy richtest du an einem anderen Ort ein: [Lass dir melden, wenn etwas nicht stimmt](alerts.de.md).

## Was sonst auf der Seite steht

- **"Feste Adressen"**: nur für ein Gerät, das die anderen nicht selbst finden, zum Beispiel ein Server mit einer festen Adresse im Internet. Schreibe eine pro Zeile, zum Beispiel `tcp://203.0.113.5:22000`, und klicke auf "Adressen speichern". Die meisten lassen das leer.
- **"Geräte-ID"**: ein langer Text, an dem sich die Geräte erkennen. Im Alltag brauchst du ihn nicht.
- **"Updates"**: siehe [Updates](updates.de.md).
- **"Datenverkehr"**: wie viel dieses Gerät von jedem anderen empfangen und an es gesendet hat: heute, in den letzten 7 Tagen und insgesamt.
- **"Erweitert"**: wo das Programm `blackup` liegt. Ändere das nur, wenn du es an einem ungewöhnlichen Ort installiert hast.

## Auf der Kommandozeile

```bash
blackup device name                      # den Namen zeigen
blackup device name travel-laptop        # ihn ändern
blackup device addresses                 # die festen Adressen zeigen
blackup device addresses set tcp://203.0.113.5:22000
blackup device addresses clear
blackup stats                            # Datenverkehr
```

Sprache, Farben, Benachrichtigungen und den Start des Symbols stellst du nur im Fenster ein. Weitere Einstellungen stehen in einer Datei: [config.json und Umgebung](configuration.de.md).

## Was schiefgehen kann

- **Das Umbenennen wird abgelehnt.** Während einer Pause oder gleich nach dem Beitritt zu einem Pool kann blackup den anderen den neuen Namen nicht mitteilen. Setze fort, oder versuche es etwas später noch einmal.
- **Die anderen Geräte zeigen noch den alten Namen.** Sie erfahren den neuen, sobald sie das nächste Mal verbunden sind.
- **Dein Computer heisst danach nicht anders.** Der neue Name gilt nur in blackup.
