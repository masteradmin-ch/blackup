# Glossar

*English: [glossary.md](glossary.md)*

Das brauchst du, wenn dir ein Wort auf einer anderen Seite neu ist.

- **Alarm:** eine Meldung über etwas, das dich braucht, zum Beispiel ein fehlgeschlagenes Backup. Ein *Hinweis* ist nur gut zu wissen. Siehe [Zustände und Meldungen](states-and-messages.de.md#meldungen).
- **Backup:** eine Kopie eines Pools zu einem bestimmten Zeitpunkt, an einem anderen Ort. Anders als beim Synchronisieren bleibt darin, was du später löschst. Siehe [Brauche ich einen Hub?](need-a-hub.de.md)
- **borg:** das Programm, mit dem der Hub Backups macht. Du begegnest ihm nur im [Notfall](emergency.de.md).
- **Daemon:** ein Programm, das ohne Fenster im Hintergrund arbeitet. Der Daemon von blackup synchronisiert; das Fenster zeigt es nur.
- **Einladungscode:** ein geheimer Text, der mit `BLK1-` beginnt. Wer ihn hat, kann dem Pool beitreten, solange dieser offen ist. Behandle ihn wie ein Passwort.
- **Fingerabdruck:** ein kurzer Code, an dem du einen Server sicher erkennst. Vergleiche ihn, wenn ein Befehl danach fragt.
- **Frühere Version:** eine Datei, wie sie vorher war. Siehe [Woher die Versionen kommen](where-versions-come-from.de.md).
- **Gerät:** ein Computer, auf dem blackup läuft.
- **Geschlossener Pool:** Niemand kann beitreten, auch nicht mit einem gültigen Einladungscode.
- **Hub:** ein Gerät, das immer an ist. Es gibt Änderungen weiter und kann Backups machen. Siehe [Brauche ich einen Hub?](need-a-hub.de.md)
- **Ignorierliste:** Namen und Muster von Dateien, die nicht synchronisiert werden. Siehe [Dateien, die nicht synchronisiert werden](ignored-files.de.md).
- **Kommandozeile, Terminal:** ein Fenster, in das du Befehle tippst. blackup lässt sich dort bedienen und in seinem eigenen Fenster.
- **Konflikt:** Zwei Geräte haben dieselbe Datei geändert, bevor sie sich abgeglichen haben. blackup behält beide Versionen und fragt dich. Siehe [Eine Datei, zwei Versionen](conflicts.de.md).
- **Mitglied:** ein Gerät, das zu einem Pool gehört.
- **ntfy:** eine kostenlose App, die Meldungen aufs Handy bringt. Siehe [Lass dir melden, wenn etwas nicht stimmt](alerts.de.md).
- **Papierschlüssel** (paper key): einer der zwei Schlüssel zum Backup, einer pro Pool. Du brauchst ihn, wenn der Schlüssel im Backup beschädigt ist.
- **Passphrase:** der Hauptschlüssel zum Backup, eine pro Hub. Ohne sie kann niemand das Backup lesen.
- **Pool:** ein Ordner, der auf mehreren Geräten gleich ist, zusammen mit der Liste dieser Geräte.
- **Port:** eine nummerierte Tür, durch die Programme übers Netz miteinander reden. blackup benutzt 22000.
- **SSH:** der verschlüsselte Weg, sich auf einem anderen Computer anzumelden oder dort Befehle auszuführen.
- **Stand:** wie ein Pool zum Zeitpunkt eines Backups aussah.
- **Storage Box:** gemieteter Speicherplatz beim Anbieter Hetzner. Dort legt der Hub seine Backups ab.
- **Synchronisieren:** Dateien auf mehreren Geräten gleich halten.
- **Syncthing:** das Programm, das die Dateien zwischen den Geräten überträgt. blackup startet und steuert es.
- **systemd:** der Teil von Linux, der Programme im Hintergrund startet, auch blackup.
- **Topic:** bei ntfy der geheime Name, unter dem Meldungen ankommen.
- **Tray-Symbol:** das kleine Symbol neben der Uhr (Tray). Siehe [Das Tray-Symbol](tray-icon.de.md).
- **Uptime Kuma:** ein Programm, das Server überwacht und Alarm schlägt, wenn einer nicht mehr antwortet.
- **Vermittlungsserver** (Relay): ein Server im Internet, der Daten weiterreicht, wenn sich zwei Geräte nicht direkt erreichen. Lesen kann er sie nicht.
- **Zurücksetzen:** einer Datei oder einem Ordner wieder den früheren Inhalt geben, auf allen Geräten.
