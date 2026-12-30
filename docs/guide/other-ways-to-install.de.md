# Andere Wege der Installation

*English: [other-ways-to-install.md](other-ways-to-install.md)*

Das brauchst du, wenn der normale Weg auf der Seite [Installieren](install.de.md) nicht passt: eine bestimmte Version, kein Internet, kein systemd oder selbst gebaut. Syncthing 2 braucht es in jedem Fall.

## Optionen des Installationsskripts

```bash
bash install.sh [--version vX.Y.Z] [--no-gui] [--no-service] [--from DIR] [--prefix DIR]
```

| Option | Wirkung |
|---|---|
| (keine) | die neueste Version, mit dem Fenster |
| `--version v0.8.0` | genau diese Version |
| `--no-gui` | ohne das Fenster |
| `--no-service` | richtet den Start bei der Anmeldung nicht ein und startet blackup nicht neu |
| `--from DIR` | nimmt die Dateien aus dem Ordner `DIR` statt aus dem Internet |
| `--prefix DIR` | installiert zum Ausprobieren unter `DIR` statt `~/.local`. Dein richtiges blackup bleibt unberührt |

Das Skript prüft jede Datei mit den Prüfsummen der veröffentlichten Version. Stimmt eine nicht, installiert es nichts. Das schützt vor kaputten Downloads. Vor einer gefälschten Version schützt es nicht, denn die Prüfsummen stammen vom selben Ort.

Es legt diese Dateien an:

| Datei | Was es ist |
|---|---|
| `~/.local/bin/blackup` | das Programm für den Hintergrund und die Kommandozeile |
| `~/.local/bin/blackup-gui` | das Fenster |
| `~/.local/share/applications/blackup-gui.desktop` | der Eintrag im Menü deines Desktops |
| `~/.local/share/icons/hicolor/128x128/apps/blackup-gui.png` | sein Symbol |
| `~/.config/systemd/user/blackup.service` | startet blackup, wenn du dich anmeldest |

Beim ersten Start legt das Fenster noch `~/.config/autostart/blackup-gui.desktop` an, damit das Symbol neben der Uhr (Tray) bei der Anmeldung erscheint.

## Ohne Internet

1. Öffne auf einem Computer mit Internet die [Veröffentlichungen auf GitHub](https://github.com/masteradmin-ch/blackup/releases/latest) und lade alle Dateien, die dort stehen, in einen Ordner. Die Datei `install.sh` ist nicht dabei. Hole sie wie unter [Installieren](install.de.md#2-blackup-installieren) beschrieben und lege sie in denselben Ordner.
2. Kopiere den Ordner auf den anderen Computer, zum Beispiel mit einem USB-Stick.
3. Führe dort in diesem Ordner aus:

   ```bash
   bash install.sh --from .
   ```

## Von Hand, ohne das Skript

So installierst du nur die Kommandozeile. Lade die Dateien der Version in einen leeren Ordner, öffne dort ein Terminal und führe aus:

```bash
sha256sum -c SHA256SUMS                # jede Zeile muss mit OK enden
install -Dm755 blackup-linux-amd64 ~/.local/bin/blackup
mkdir -p ~/.config/systemd/user
sed "s|@BINDIR@|$HOME/.local/bin|" blackup.service.in > ~/.config/systemd/user/blackup.service
systemctl --user daemon-reload
systemctl --user enable --now blackup
blackup status
```

## Aus dem Quellcode

Auch so installierst du nur die Kommandozeile. Du brauchst `git`, `make` und Go 1.26 oder neuer.

```bash
git clone https://github.com/masteradmin-ch/blackup.git
cd blackup
make install
systemctl --user enable --now blackup
```

Zum Aktualisieren führst du `git pull`, `make install` und `systemctl --user restart blackup` aus. `blackup update` geht mit einem selbst gebauten blackup nicht. Wie du das Fenster baust: [Entwicklung](../development.de.md).

## Laufen lassen, ohne dass jemand angemeldet ist

Normalerweise hört blackup auf, wenn du dich abmeldest. Auf einem Computer, der immer läuft, erlaubst du ihm so, weiterzumachen:

```bash
sudo loginctl enable-linger $USER
```

Ab dann startet es auch mit dem Computer. `sudo loginctl disable-linger $USER` macht das rückgängig.

## Ohne systemd

systemd ist der Teil der meisten Linux-Systeme, der Programme im Hintergrund startet. Wo es fehlt, zum Beispiel in vielen Containern, startest du blackup selbst:

```bash
mkdir -p ~/.local/state/blackup
nohup setsid ~/.local/bin/blackup daemon >>~/.local/state/blackup/daemon.log 2>&1 &
```

Oder klicke im Fenster auf "blackup starten". Ein zweiter Start schadet nicht: Er beendet sich von selbst. Meldungen stehen in der Datei `~/.local/state/blackup/daemon.log`.

So hältst du es an:

```bash
pkill -u "$(id -u)" -f "^$HOME/.local/bin/blackup daemon"
```

Soll es bei jeder Anmeldung starten, schreibe den Startbefehl in eine Datei, die dann ausgeführt wird, zum Beispiel `~/.profile`. Ein fertiges Skript: [Betrieb ohne systemd](../operation.de.md#4-betrieb-ohne-systemd).

## Befehle mit der Tabulatortaste ergänzen

Für die Shell bash, wenn das Paket `bash-completion` installiert ist:

```bash
mkdir -p ~/.local/share/bash-completion/completions
blackup completion bash > ~/.local/share/bash-completion/completions/blackup
```

Öffne ein neues Terminal. Für die anderen Shells erklären es `blackup completion zsh --help` und `blackup completion fish --help`.

## Was schiefgehen kann

- **"missing in … : …".** Bei `--from` fehlt eine Datei im Ordner. Alle Dateien der Version und `SHA256SUMS` müssen dort liegen.
- **"checksum mismatch: nothing was installed".** Eine Datei ist beschädigt. Lade sie noch einmal herunter.
- **"refusing path with whitespace …".** Ordner mit Leerzeichen oder Sonderzeichen nimmt das Skript nicht an. Wähle mit `--prefix` einen anderen.
- **"unit blackup is disabled: left that way".** Du hast den Start bei der Anmeldung früher ausgeschaltet. Das Skript lässt es dabei. So schaltest du ihn wieder ein: `systemctl --user enable blackup`.
- **In einem Container startet das Fenster langsam.** Ohne FUSE, einen Teil von Linux, muss es sich bei jedem Start entpacken. Das dauert ein paar Sekunden.
