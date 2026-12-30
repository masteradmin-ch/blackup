# Der Beitritt wird nicht fertig

*English: [joining-does-not-finish.md](joining-does-not-finish.md)*

Das brauchst du, wenn du auf einem neuen Gerät einen Einladungscode eingegeben hast und der Pool bei "Tritt bei" stehen bleibt oder "Nicht aufgenommen" zeigt.

Ein anderes Gerät, das schon im Pool ist, muss das neue hereinlassen. Das macht es von selbst, aber es muss an sein, und der Code muss stimmen.

## "Tritt bei": Das neue Gerät wartet

Es hat noch kein Gerät des Pools erreicht.

1. Schalte ein Gerät ein, das schon im Pool ist, und sorg dafür, dass blackup dort läuft und nicht pausiert ist.
2. Warte ein paar Minuten. Der Beitritt wird von selbst fertig, auch Stunden später. Du musst den Code nicht noch einmal eingeben.
3. Passiert nichts, obwohl beide an sind, siehe [Geräte finden sich nicht](devices-do-not-connect.de.md).

Auf der Kommandozeile heisst dieser Zustand `waiting-for-member`.

## "Nicht aufgenommen": Das neue Gerät wurde abgewiesen

Es hat ein Gerät erreicht, wurde aber nicht hereingelassen. Dafür gibt es drei Gründe:

| Grund | Was tun |
|---|---|
| Der Pool ist geschlossen | Auf einem Gerät im Pool: Öffne den Pool, wähle den Reiter "Einstellungen" und klicke auf "Pool öffnen", oder führe `blackup pool open Documents` aus. Der Rest geht von selbst, kann aber 10 Minuten dauern. |
| Der Code ist alt | Er ändert sich jedes Mal, wenn ein Gerät aus dem Pool entfernt wird. Hol einen neuen, siehe unten. |
| Kurz davor wurde es mit einem falschen Code versucht | Warte 10 Minuten. Danach versucht es blackup von selbst wieder. |

So trittst du mit einem neuen Code bei:

1. Öffne auf einem Gerät im Pool den Pool und klicke auf "Gerät einladen", dann auf "Code kopieren". Oder führe `blackup pool invite Documents` aus.
2. Verlasse auf dem neuen Gerät den Pool, der nicht geklappt hat: im Reiter "Einstellungen" mit "Pool verlassen", oder mit `blackup pool leave Documents`. Deine Dateien bleiben.
3. Klicke auf "Pool hinzufügen", dann auf "Mit einem Code beitreten", und füge den neuen Code ein. Oder führe `blackup pool join -` aus, füge den Code ein und drücke Enter.

## Der Beitritt hat geklappt, aber es kommen keine Dateien

- **`sync-waiting`** auf der Kommandozeile: Das Gerät ist aufgenommen und wartet auf die Liste der Dateien. Das hört von selbst auf, sobald ein anderes Gerät online ist.
- **"Überträgt":** Die Dateien sind unterwegs. Bei grossen Pools dauert das.

## Meldungen beim Eingeben des Codes

| Meldung | Was tun |
|---|---|
| `invalid invite code: …` | Ein Teil fehlt, oder es ist etwas zu viel. Der Code beginnt mit `BLK1-`. Kopiere ihn noch einmal ganz. |
| `this device is already in pool …` | Nichts. Das Gerät ist schon in diesem Pool. |
| `pool … is still known here (…); run 'blackup pool leave …' first` | Verlasse den alten Eintrag, wie es die Meldung sagt, und tritt noch einmal bei. |
| `a pool named … already exists on this device; choose another local name with --name` | `blackup pool join - --name Documents-2`. Der Name gilt nur auf diesem Gerät. |
| `… exists and is not empty; pass --path to join into it` | Im Ordner liegen schon Dateien. Sollen sie zum Pool gehören, nenne den Ordner: `blackup pool join - --path /home/you/documents`. Sonst nimm einen anderen Ordner. |

## Was schiefgehen kann

- **Du hast ein Gerät entfernt, und es kommt nicht mehr hinein.** Das ist so gewollt: Der alte Code gilt nicht mehr. Lade es mit einem neuen ein.
- **Du hast den Code an die falsche Person geschickt.** Schliesse den Pool sofort. Ein geschlossener Pool lässt niemanden herein, auch nicht mit dem richtigen Code. Ist schon jemand Fremdes drin, entferne das Gerät; damit wird auch der Code erneuert. Siehe [Geräte in einem Pool](pool-devices.de.md).
