# Installieren

*English: [install.md](install.md)*

Das machst du einmal auf jedem Gerät, das Ordner teilen soll. Es dauert ein paar Minuten.

Einen Film gibt es hier nicht, denn alles passiert in einem Terminal: einem Fenster, in das du Befehle tippst. Auf den meisten Desktops steht es im Menü unter "Terminal" oder "Konsole". Kopiere die Befehle dieser Seite Zeile für Zeile.

## Was du brauchst

- **Linux auf einem normalen 64-Bit-PC.** `uname -m` muss `x86_64` ausgeben. Eine fertige Version für ARM, etwa den Raspberry Pi, gibt es nicht.
- **Für das Fenster: Ubuntu 24.04, Debian 13, Fedora 40 oder neuer.** Auf einem älteren System installierst du nur die Kommandozeile, siehe unten.
- **Syncthing 2.** Es überträgt die Dateien. Debian 13 und Ubuntu 24.04 haben in ihren eigenen Paketen Version 1, und die ist zu alt.

Du brauchst kein Konto, und blackup selbst braucht kein Administrator-Passwort. Nur die Installation von Syncthing verlangt eines.

## 1. Syncthing 2 installieren

**Fedora:**

```bash
sudo dnf install syncthing
```

**Arch Linux:**

```bash
sudo pacman -S syncthing
```

**Debian und Ubuntu:** Füge zuerst die Paketquelle des Syncthing-Projekts hinzu und installiere dann daraus. Die Befehle stammen von [apt.syncthing.net](https://apt.syncthing.net):

```bash
sudo apt-get update
sudo apt-get install curl
sudo mkdir -p /etc/apt/keyrings
sudo curl -L -o /etc/apt/keyrings/syncthing-archive-keyring.gpg https://syncthing.net/release-key.gpg
echo "deb [signed-by=/etc/apt/keyrings/syncthing-archive-keyring.gpg] https://apt.syncthing.net/ syncthing stable-v2" | sudo tee /etc/apt/sources.list.d/syncthing.list
sudo apt-get update
sudo apt-get install syncthing
```

**Andere Distributionen:** Ist das Paket dort zu alt, lade das Programm von [syncthing.net](https://syncthing.net/downloads/) herunter, entpacke es und kopiere die Datei `syncthing` nach `/usr/local/bin`.

Prüfe jetzt die Version:

```bash
syncthing --version
```

Die Zeile muss mit `syncthing v2` beginnen. Starten oder einrichten musst du Syncthing nicht. Das macht blackup.

## 2. blackup installieren

```bash
curl -fsSLO https://raw.githubusercontent.com/masteradmin-ch/blackup/main/scripts/install.sh
bash install.sh
```

Die erste Zeile lädt das Installationsskript herunter. Du kannst es öffnen und lesen, bevor du es ausführst. Die zweite Zeile lädt die neueste Version, prüft, ob die Dateien vollständig und unbeschädigt sind, und installiert sie nur für deinen Benutzer.

Am Ende siehst du Zeilen wie diese:

```
installed /home/you/.local/bin/blackup
installed /home/you/.local/bin/blackup-gui (menu entry: blackup; it adds its own autostart entry on first start)
daemon restarted (systemd user unit blackup)
```

Fehlt etwas, steht es in den letzten Zeilen: `Missing: Syncthing 2 …` heisst zurück zu Schritt 1, und `The window needs glibc 2.39 …` heisst, dass dieses System für das Fenster zu alt ist. Installiert ist blackup in beiden Fällen.

Der "daemon" ist der Teil von blackup, der im Hintergrund arbeitet. Ab jetzt startet er, wenn du dich anmeldest, und läuft, solange du angemeldet bist.

**Ohne das Fenster**, zum Beispiel auf einem Server oder einem älteren System:

```bash
bash install.sh --no-gui
```

## 3. Prüfen, ob es läuft

```bash
blackup status
```

Das sieht so aus (die Kommandozeile spricht Englisch):

```
Device:    laptop (2BGCBH4-…)
Version:   blackup v0.8.0
Syncthing: v2.2.0 running (pid 2750), 0 restart(s)

No pools yet. Create one with: blackup pool create <name> --path <dir>
```

## 4. Das Fenster öffnen

Öffne das Menü deines Desktops und starte "blackup". Die Übersicht sagt "Noch keine Pools." und bietet "Pool anlegen" und "Pool beitreten" an. Ausserdem erscheint ein kleines [Symbol neben der Uhr (Tray)](tray-icon.de.md).

Nach diesem ersten Start kommt das Symbol bei jeder Anmeldung von selbst wieder.

Weiter: [Dein erster Pool](first-pool.de.md)

## Was schiefgehen kann

- **`blackup: command not found`.** Dein Terminal sucht noch nicht im Ordner `~/.local/bin`. Melde dich ab und wieder an. Hilft das nicht, führe `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile` aus und melde dich noch einmal neu an.
- **`blackup daemon is not running`.** Meist fehlt Syncthing oder es ist zu alt. Das Installationsskript sagt das in seinen letzten Zeilen. Führe `syncthing --version` aus und wiederhole Schritt 1. blackup versucht es alle paar Sekunden neu und startet dann von selbst. Den Grund zeigt `journalctl --user -u blackup -n 20`. Mehr: [blackup startet nicht](does-not-start.de.md).
- **`curl: command not found`.** Installiere es: `sudo apt-get install curl` oder `sudo dnf install curl`.
- **Das Fenster geht nicht auf.** Starte es im Terminal, dann siehst du die Meldung: `~/.local/bin/blackup-gui`. `GLIBC_2.39 not found` heisst, dass dein System für das Fenster zu alt ist (auch das Installationsskript sagt das). Die Kommandozeile geht trotzdem. Mehr: [Symbol neben der Uhr und Fenster](tray-and-window.de.md).
- **Unter GNOME siehst du kein Symbol.** GNOME zeigt solche Symbole nur mit einer Erweiterung, siehe [Tray-Symbol](tray-icon.de.md).
- **`no systemd user session`.** Dein System startet Programme auf andere Art, zum Beispiel in einem Container. Starte blackup dann mit "blackup starten" im Fenster oder wie unter [Ohne systemd](other-ways-to-install.de.md#ohne-systemd) beschrieben.
- **Du verwendest selbst schon Syncthing.** Beide wollen den Port 22000 (ein Port ist ein nummerierter Eingang für Netzwerkverbindungen). Sie können nebeneinander laufen, aber gib blackup einen anderen: [Geräte finden sich nicht](devices-do-not-connect.de.md).

## Andere Wege

- **Aus dem Quellcode** (nur die Kommandozeile, braucht Go 1.26 oder neuer): `git clone https://github.com/masteradmin-ch/blackup.git`, dann weiter mit [Aus dem Quellcode](other-ways-to-install.de.md#aus-dem-quellcode).
- **Ohne Internet, von Hand oder eine bestimmte Version:** [Andere Wege der Installation](other-ways-to-install.de.md).
- **Auf einem Gerät, das ohne Anmeldung laufen soll:** [Laufen lassen, ohne dass jemand angemeldet ist](other-ways-to-install.de.md#laufen-lassen-ohne-dass-jemand-angemeldet-ist).
- **Auf einem Hub:** nicht mit diesem Skript, siehe [Einen Hub einrichten](set-up-a-hub.de.md).
- **blackup wieder entfernen:** [Zurückgehen oder deinstallieren](go-back-or-uninstall.de.md). Deine Dateien bleiben.
