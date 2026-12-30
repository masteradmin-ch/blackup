# Devices do not find each other

*Deutsch: [devices-do-not-connect.de.md](devices-do-not-connect.de.md)*

You need this when both devices are on, but each shows the other as "Offline", or when syncing is much slower than your network.

Normally you do not have to set up anything. The devices find each other in the home network and over the internet. If no direct way works, they use a relay server on the internet. It passes the data on without being able to read it, but it is slower.

## Check in this order

1. **Is blackup running on both devices, and not paused?** The window says so on the overview, the terminal with `blackup status`. A paused device looks "Offline" to the others.
2. **Are both connected to the network?** Wait two minutes after switching on or changing the network.
3. **Are both in the pool?** The tab "Devices" of the pool has to list both, on both sides. If one is still joining, see [Joining does not finish](joining-does-not-finish.md).
4. **Does a firewall block it?** blackup uses port 22000, TCP and UDP. It is enough if one of the two devices can be reached on it. With the firewall ufw:

   ```bash
   sudo ufw allow 22000
   ```

5. **Is the port taken?** This is so when you also run Syncthing yourself, which uses the same port:

   ```bash
   ss -tulpn | grep 22000
   ```

   If two programs want it, give blackup another port with `listen_addresses`, see [config.json and environment](configuration.md).

## If one device always has the same address

A server or a hub usually has a fixed address. Announce it, and the others find it even when the search over the internet fails. The set-up of a hub does this by itself.

In the window of that device: "Settings", "This device". Enter the address in the field "Fixed addresses (one per line, …)" and click "Save addresses".

On the command line of that device:

```bash
blackup device addresses set tcp://203.0.113.5:22000 quic://203.0.113.5:22000
blackup device addresses                    # what is announced, and in which pools
blackup device addresses clear              # take it back
```

A device that moves between networks, such as a laptop, needs no fixed address.

## See whether data is flowing

```bash
blackup pool show Documents                              # who is online, who is up to date
blackup pool pending Documents --device desktop          # what the desktop still lacks
blackup stats                                            # how much has gone to and from each device
```

## What can go wrong

- **It works at home but not in a hotel or at work.** Such networks often block a lot. blackup tries relay servers. If they are blocked too, it syncs when you are back; nothing is lost.
- **The devices are never on at the same time.** Then they cannot find each other. An always-on device between them helps: [Do I need a hub?](need-a-hub.md)
- **The fixed address has changed.** The devices still find each other in other ways, only slower. Correct the address.
