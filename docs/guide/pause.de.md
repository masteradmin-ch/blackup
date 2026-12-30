# Pause

*English: [pause.md](pause.md)*

Das brauchst du, wenn die Synchronisation eine Weile ruhen soll, zum Beispiel um unterwegs Akku zu sparen oder eine Mobilverbindung frei zu halten.

[Film: Eine Stunde pausieren und weitermachen](https://blackup.app/films/de/pause.mp4)

Im Film wird unten links auf "Pausieren" geklickt und "Für 1 Stunde" gewählt. Der Kasten oben sagt jetzt, bis wann pausiert ist. Ein Klick auf "Fortsetzen" beendet die Pause vorzeitig, und bald steht wieder "Alles in Ordnung" da.

## Im Fenster

1. Klicke unten links auf "Pausieren". Du findest es auch im Menü des [Symbols neben der Uhr (Tray)](tray-icon.de.md).
2. Wähle, wie lange: "Für 1 Stunde", "Bis morgen früh" (6 Uhr) oder "Bis ich fortsetze".
3. Willst du die Pause vorzeitig beenden, klicke an derselben Stelle auf "Fortsetzen".

Die Pause gilt für alle Pools **dieses Geräts**, in beide Richtungen. Du arbeitest mit deinen Dateien weiter wie gewohnt. Was sich inzwischen ändert, hier oder auf den anderen Geräten, wird danach nachgeholt.

Die Pause bleibt auch nach einem Neustart des Computers bestehen.

## Auf der Kommandozeile

```bash
blackup pause                  # bis du fortsetzt
blackup pause --for 1h         # oder 90m, 8h
blackup pause --until 18:00    # bis zu dieser Uhrzeit, heute oder morgen
blackup resume
```

## Was während der Pause nicht geht

Alles, wofür es die anderen Geräte braucht: einen Pool anlegen oder ihm beitreten, ein Gerät einladen oder entfernen, bei einem Konflikt eine Version wählen, das Gerät umbenennen. Das Fenster sagt dann "Die Synchronisation ist pausiert" und bietet "Fortsetzen" an.

Nachschauen, frühere Versionen zurückholen und die meisten Einstellungen gehen weiterhin. Die ganze Liste: [Pausieren](../operation.de.md#61-was-während-der-pause-abgelehnt-wird).

Die anderen Geräte erfahren nicht, dass du pausiert hast. Für sie ist dieses Gerät einfach offline. Untereinander synchronisieren sie weiter.

## Was schiefgehen kann

- **Du hast die Pause vergessen.** Nach 24 Stunden erinnert dich eine Meldung. Bis dahin hinkt nur dieses Gerät hinterher.
- **Danach hat eine Datei zwei Versionen.** Du hast sie während der Pause geändert, und ein anderes Gerät auch. Siehe [Eine Datei, zwei Versionen](conflicts.de.md).
- **"Die Synchronisation ist nach der Pause nicht wieder angelaufen".** blackup versucht es von selbst weiter. Klicke auf "Nochmals versuchen". Bleibt es dabei, starte den Computer neu. Mehr: [Wenn Syncthing nicht wieder startet](../operation.de.md#64-wenn-syncthing-nicht-wieder-startet).
- **Du findest den Knopf nicht.** Er ist nur da, solange blackup läuft.
