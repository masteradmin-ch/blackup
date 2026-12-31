# Dateien und Ordner

*English: [files-and-folders.md](files-and-folders.md)*

Das brauchst du, wenn du wissen willst, wo blackup was ablegt, zum Beispiel um seine Einstellungen zu kopieren oder es zu entfernen.

## In einem Pool-Ordner

Neben deinen eigenen Dateien liegen dort diese. Sie beginnen mit einem Punkt und sind darum versteckt. Synchronisiert werden sie nicht.

| Name | Was es ist |
|---|---|
| `.stversions` | ersetzte und gelöschte Dateien, siehe [Was mit deinen Dateien passiert](your-files.de.md). In `.blackup-ignored` darin liegen [beiseitegelegte ignorierte Dateien](ignored-files.de.md#wo-die-dateien-sind-und-wie-lange) |
| `.stignore` | die [Ignorierliste](ignored-files.de.md); blackup schreibt sie, ändere sie also im Fenster oder mit `blackup pool ignores` |
| `.stfolder` | eine Markierung von Syncthing. Lösche sie nicht: Ohne sie hört die Synchronisation dieses Ordners auf |

Hast du einen Pool verlassen, darfst du alle drei löschen. Mit `.stversions` sind auch die aufbewahrten Dateien weg.

## Die Dateien von blackup selbst

`~` ist dein persönlicher Ordner. "Zustand" ist, was blackup sich über seine Arbeit merkt.

| Was | Standardort | Mit gesetztem `BLACKUP_HOME` |
|---|---|---|
| Einstellungen (`config.json`) | `~/.config/blackup/` | `$BLACKUP_HOME/` |
| Zustand: `state.json`, Syncthing-Home `syncthing/`, Pool-Steuerdaten `pools/`, Verlauf, `aside.json`, `backup/`, `notify/`, `remote/`, `catalogue/` (0700) | `~/.local/state/blackup/` | `$BLACKUP_HOME/` |
| Daemon-Socket `blackup.sock` | `$XDG_RUNTIME_DIR/` (meist `/run/user/<uid>`), falls das der private Ordner des Benutzers ist; sonst `/run/user/<uid>/`, falls das der private Ordner des Benutzers ist, sonst der Zustandsordner | `$BLACKUP_HOME/` |
| GUI-Einstellungen `gui.json` / `gui-state.json` | `~/.config/blackup/` / `~/.local/state/blackup/` | `$BLACKUP_HOME/gui/` |
| Schlüssel für Wiederherstellungen über den Hub | `~/.ssh/blackup_restore` | `$BLACKUP_HOME/remote/id_ed25519` |
| wiederhergestellte Dateien (`restore_dir`) | `~/blackup-restore/` | gleich, ausser in `config.json` gesetzt |

`BLACKUP_HOME` ist für Tests und für mehrere unabhängige Instanzen auf demselben Rechner gedacht. Kommandozeile, Fenster und das Programm im Hintergrund müssen alle denselben Wert sehen ([warum](configuration.de.md#umgebungsvariablen)).

Welche Dateien die Installation anlegt: [Andere Wege der Installation](other-ways-to-install.de.md#optionen-des-installationsskripts). Wie du alles entfernst: [Zurückgehen oder deinstallieren](go-back-or-uninstall.de.md#deinstallieren).
