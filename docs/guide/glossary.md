# Glossary

*Deutsch: [glossary.de.md](glossary.de.md)*

You need this when a word on another page is new to you.

- **Alarm:** a message about something that needs you, for example a failing backup. A *hint* is only good to know. See [States and messages](states-and-messages.md#messages).
- **Backup:** a copy of a pool at a certain time, in another place. Unlike syncing, a backup keeps what you delete later. See [Do I need a hub?](need-a-hub.md)
- **borg:** the program the hub uses to make backups. You only meet it in an [emergency](emergency.md).
- **Closed pool:** nobody can join it, not even with a valid invite code.
- **Command line, terminal:** a window in which you type commands. blackup can be used there and in its own window.
- **Conflict:** two devices changed the same file before they synced. blackup keeps both versions and asks you. See [One file, two versions](conflicts.md).
- **Daemon:** a program that works in the background without a window. blackup's daemon does the syncing; the window only shows it.
- **Device:** a computer on which blackup runs.
- **Earlier version:** a file as it was before. See [Where versions come from](where-versions-come-from.md).
- **Fingerprint:** a short code by which you recognise a server for certain. Compare it when a command asks you to.
- **Hub:** a device that is always on. It passes changes on and can make backups. See [Do I need a hub?](need-a-hub.md)
- **Ignore list:** names and patterns of files that are not synced. See [Files that are not synced](ignored-files.md).
- **Invite code:** a secret text that begins with `BLK1-`. Whoever has it can join the pool while it is open. Treat it like a password.
- **Member:** a device that belongs to a pool.
- **ntfy:** a free app that receives messages on the phone. See [Get told when something is wrong](alerts.md).
- **Paper key:** one of the two keys to the backup, one per pool. You need it if the key inside the backup is damaged.
- **Passphrase:** the main key to the backup, one per hub. Without it nobody can read the backup.
- **Pool:** a folder that is the same on several devices, together with the list of these devices.
- **Port:** a numbered door through which programs talk over the network. blackup uses 22000.
- **Relay server:** a server on the internet that passes data on when two devices cannot reach each other directly. It cannot read them.
- **Reset:** give a file or folder its earlier content again, on all devices.
- **SSH:** the encrypted way to log in to another computer or to run commands there.
- **State:** how a pool looked at the time of a backup.
- **Storage Box:** storage space for rent at the provider Hetzner. The hub puts its backups there.
- **Sync:** keep files the same on several devices.
- **Syncthing:** the program that transfers the files between the devices. blackup starts and controls it.
- **systemd:** the part of Linux that starts programs in the background, among them blackup.
- **Topic:** in ntfy, the secret name under which messages arrive.
- **Tray icon:** the small symbol beside the clock. See [The tray icon](tray-icon.md).
- **Uptime Kuma:** a program that watches servers and raises an alarm when one stops answering.
