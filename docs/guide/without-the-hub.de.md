# Ohne den Hub

*English: [without-the-hub.md](without-the-hub.md)*

Das brauchst du, wenn du keinen Hub hast oder ihn gerade nicht erreichst, zum Beispiel unterwegs.

## Was trotzdem geht

| | Gar kein Hub | Es gibt einen Hub, aber er ist nicht erreichbar |
|---|---|---|
| Synchronisieren zwischen deinen Geräten | ja, solange sie online sind | ja, solange sie online sind |
| Sehen und zurückholen, was dieses Gerät aufbewahrt hat | ja | ja |
| Frühere Tage ansehen | nein | ja, in der zuletzt geholten Liste |
| Gelöschte Dateien suchen | nur solche, die dieses Gerät aufbewahrt hat | ja, in derselben Liste |
| Einen Stand vom Hub oder aus dem Backup holen | nein | erst, wenn der Hub wieder antwortet |

Eine Ausnahme ist ein Gerät, das selbst Backups macht: Seine eigenen Backups gehen ohne Hub.

## Im Fenster, wenn der Hub nicht erreichbar ist

1. Öffne den Pool und wähle den Reiter "Frühere Versionen".
2. Der Hinweis "Der Hub ist nicht erreichbar" sagt, von wann die Liste ist. Blättern, suchen und frühere Tage wählen geht wie gewohnt.
3. Versionen mit dem Vermerk "auf diesem Gerät" kannst du jetzt zurückholen.
4. Bei allen anderen steht "Gerade nicht möglich: Der Hub ist nicht erreichbar." Hol sie später, wenn der Hub antwortet.

Diese Liste gibt es nur, wenn du "Frühere Versionen" dieses Pools auf diesem Gerät schon einmal geöffnet hast, als der Hub erreichbar war. Öffne den Reiter also einmal, bevor du verreist.

Der Hub macht seine Backups von selbst weiter. Dass dein Gerät ihn nicht erreicht, heisst nicht, dass ein Backup fehlgeschlagen ist.

## Auf der Kommandozeile

```bash
blackup pool browse Documents --search norway          # nimmt die letzte Liste und sagt, wie alt sie ist
blackup pool versions Documents budget-2026.ods        # zeigt, was dieses Gerät aufbewahrt hat
blackup pool restore Documents budget-2026.ods --version "local:budget-2026~20261220-104100.ods" --beside
```

`pool restore` mit `--at` bricht ab, solange der Hub fehlt. Sonst bekämst du vielleicht eine ältere Version als erwartet und würdest es nicht merken. Nenne stattdessen eine Version, die mit `local:` beginnt.

## Was schiefgehen kann

- **"Es ist kein Hub eingerichtet"** Dieses Gerät kennt den Hub nicht, auch wenn du vielleicht einen hast. [Verbinde es](connect-to-hub.de.md).
- **"Der Hub ist nicht erreichbar" bleibt stehen, obwohl der Hub läuft.** Mit dem Hub synchronisieren und ihn nach Versionen fragen sind zwei verschiedene Verbindungen. Die zweite läuft über SSH und muss für jedes Gerät eingerichtet werden. Siehe [Frühere Versionen fehlen](versions-missing.de.md).
- **Es lässt sich kein früherer Tag wählen.** Dieses Gerät hat die Liste nie geholt. Warte, bis der Hub erreichbar ist, und öffne den Reiter noch einmal.
