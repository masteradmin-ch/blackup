# Zurückgehen oder deinstallieren

*English: [go-back-or-uninstall.md](go-back-or-uninstall.md)*

Das brauchst du, wenn eine neue Version Ärger macht oder du blackup auf einem Gerät nicht mehr willst. In beiden Fällen bleiben deine Dateien.

## Zu einer älteren Version zurück

Misslingt ein Update, kommt die alte Version von selbst zurück. Läuft die neue, und du willst trotzdem die ältere:

1. Ist die Synchronisation pausiert, setze sie fort. Versionen vor 0.7 kennen die Pause nicht.

   ```bash
   blackup resume
   ```

2. Installiere die gewünschte Version. Ihre Nummer muss mit einem `v` beginnen:

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh
   bash install.sh --version v0.7.0
   ```

3. Prüfe sie mit `blackup version` und `blackup status`.

Geh wenn möglich nur eine Version zurück. Dass die vorherige Version mit den Daten der neuen läuft, wird vor jeder Veröffentlichung getestet. Für ältere gilt das nicht.

**Zu einer Version vor 0.6:** Entferne zuerst die Zeile mit `update_check` aus `~/.config/blackup/config.json`, oder führe `blackup update --auto-check on` aus. Sonst startet die alte Version nicht.

**Zu einer Version vor 0.8.1:** Ab dann löscht dieses Gerät [ignorierte Dateien](ignored-files.de.md#wenn-du-einen-ordner-mit-ignorierten-dateien-löschst) wieder endgültig, wenn ihr Ordner anderswo gelöscht wird. Was schon beiseitegelegt ist, bleibt, bis wieder eine neuere Version läuft oder du es löschst. Auch der Hinweis darauf bleibt bis dann in der Liste, selbst wenn du die Dateien gelöscht hast.

**Das Fenster erinnert dich jedes Mal an ein Update?** Schalte das unter "Einstellungen" mit "Einmal am Tag nach einer neuen Version suchen" aus.

## Deinstallieren

### 1. Die Pools verlassen

Dann wissen die anderen Geräte, dass dieses nicht mehr dazugehört.

1. Öffne in jedem Pool den Reiter "Einstellungen" und klicke auf "Pool verlassen", dann auf "Verlassen".
2. Warte, bis die Pools links aus der Liste verschwunden sind. Dafür muss ein anderes Gerät des Pools an sein.

Auf der Kommandozeile: `blackup pool leave Documents` für jeden Pool, danach `blackup pool list`.

Darf dieses Gerät von einem Hub wiederherstellen, nimm ihm dieses Recht auf dem Hub: [Zugriff entziehen](../hub.de.md#84-zugriff-entziehen).

### 2. Das Programm entfernen

Wähle "Beenden" im Menü des [Symbols neben der Uhr (Tray)](tray-icon.de.md). Führe dann im Terminal aus:

```bash
systemctl --user disable --now blackup
rm -f ~/.local/bin/blackup ~/.local/bin/blackup-gui \
  ~/.config/systemd/user/blackup.service \
  ~/.local/share/applications/blackup-gui.desktop \
  ~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png \
  ~/.config/autostart/blackup-gui.desktop
systemctl --user daemon-reload
```

Ohne systemd hältst du blackup an, wie es unter [Andere Wege der Installation](other-ways-to-install.de.md#ohne-systemd) steht, und löschst nur die Dateien.

### 3. Die Einstellungen entfernen, wenn du willst

```bash
rm -rf ~/.config/blackup ~/.local/state/blackup
rm -f ~/.ssh/blackup_restore ~/.ssh/blackup_restore.pub
```

Das löscht auch die Identität dieses Geräts. Installierst du blackup später wieder, gilt es als neues Gerät und muss jedem Pool noch einmal beitreten. **Auf einem Gerät, das selbst Backups macht, normalerweise dem Hub, tu das nicht:** Dort liegen auch die Schlüssel zu den Backups. Lies zuerst [Den Hub pflegen](look-after-the-hub.de.md).

### Was bleibt

- die Pool-Ordner mit allen Dateien, auch den aufbewahrten Versionen in `.stversions`
- Dateien, die du nach `~/blackup-restore` zurückgeholt hast
- Syncthing. Du entfernst es wie jedes andere Programm, zum Beispiel mit `sudo dnf remove syncthing` oder `sudo apt-get remove syncthing`. Tu das nur, wenn du es nicht selbst verwendest.

## Was schiefgehen kann

- **Du hast blackup entfernt, ohne die Pools zu verlassen.** Entferne dieses Gerät auf einem anderen: [Geräte in einem Pool](pool-devices.de.md#ein-gerät-entfernen).
- **Ein Pool verschwindet nicht aus der Liste.** Kein anderes Gerät ist erreichbar. Schalte eines ein. Gibt es keines mehr, mach trotzdem weiter.
- **`unknown field "update_check"` nach dem Zurückgehen.** Siehe oben, "Zu einer Version vor 0.6".
- **Du willst einen Hub entfernen.** Das geht anders: [Den Hub pflegen](look-after-the-hub.de.md).
