# Geräte finden sich nicht

*English: [devices-do-not-connect.md](devices-do-not-connect.md)*

Das brauchst du, wenn beide Geräte an sind, jedes das andere aber als "Offline" zeigt, oder wenn es viel langsamer geht, als dein Netz erlaubt.

Normalerweise musst du nichts einrichten. Die Geräte finden sich im Heimnetz und übers Internet. Klappt kein direkter Weg, nehmen sie einen Vermittlungsserver im Internet. Er reicht die Daten weiter, ohne sie lesen zu können, ist aber langsamer.

## Der Reihe nach prüfen

1. **Läuft blackup auf beiden Geräten, und ist keines pausiert?** Im Fenster steht das in der Übersicht, im Terminal zeigt es `blackup status`. Ein pausiertes Gerät sieht für die anderen "Offline" aus.
2. **Sind beide mit dem Netz verbunden?** Warte nach dem Einschalten oder einem Netzwechsel zwei Minuten.
3. **Sind beide im Pool?** Im Reiter "Geräte" des Pools müssen beide stehen, auf beiden Seiten. Ist eines noch am Beitreten, siehe [Der Beitritt wird nicht fertig](joining-does-not-finish.de.md).
4. **Blockiert eine Firewall?** blackup benutzt Port 22000, TCP und UDP. Es genügt, wenn eines der beiden Geräte darauf erreichbar ist. Mit der Firewall ufw:

   ```bash
   sudo ufw allow 22000
   ```

5. **Ist der Port besetzt?** Das ist so, wenn du auch selbst ein Syncthing betreibst, denn es nimmt denselben Port:

   ```bash
   ss -tulpn | grep 22000
   ```

   Wollen ihn zwei Programme, gib blackup mit `listen_addresses` einen anderen, siehe [config.json und Umgebung](configuration.de.md).

## Wenn ein Gerät immer dieselbe Adresse hat

Ein Server oder ein Hub hat meist eine feste Adresse. Gib sie bekannt, dann finden ihn die anderen auch, wenn die Suche übers Internet nicht klappt. Beim Einrichten eines Hubs geschieht das von selbst.

Im Fenster dieses Geräts: "Einstellungen", "Dieses Gerät". Trag die Adresse ins Feld "Feste Adressen (eine pro Zeile, …)" ein und klicke auf "Adressen speichern".

Auf der Kommandozeile dieses Geräts:

```bash
blackup device addresses set tcp://203.0.113.5:22000 quic://203.0.113.5:22000
blackup device addresses                    # was bekannt gegeben ist, und in welchen Pools
blackup device addresses clear              # wieder zurücknehmen
```

Ein Gerät, das zwischen Netzen wechselt, etwa ein Laptop, braucht keine feste Adresse.

## Sehen, ob Daten fliessen

```bash
blackup pool show Documents                              # wer online ist, wer aktuell ist
blackup pool pending Documents --device desktop          # was dem Desktop noch fehlt
blackup stats                                            # wie viel zu und von jedem Gerät ging
```

## Was schiefgehen kann

- **Zuhause geht es, im Hotel oder bei der Arbeit nicht.** Solche Netze sperren oft vieles. blackup versucht es über Vermittlungsserver. Sind auch die gesperrt, gleicht es sich ab, wenn du zurück bist; verloren geht nichts.
- **Die Geräte sind nie gleichzeitig an.** Dann können sie sich nicht finden. Ein Gerät dazwischen, das immer läuft, hilft: [Brauche ich einen Hub?](need-a-hub.de.md)
- **Die feste Adresse hat sich geändert.** Die Geräte finden sich trotzdem noch auf anderen Wegen, nur langsamer. Korrigiere die Adresse.
