# Get told when something is wrong

*Deutsch: [alerts.de.md](alerts.de.md)*

You need this so that you do not have to look: blackup writes to you when backups fail, a disk is full or syncing has been paused for too long.

There are three ways, and you can use several at once:

| Way | What you need |
|---|---|
| Phone | the free app ntfy; no account needed |
| Email | a mailbox that may send mail, with its server name and password |
| Uptime Kuma | your own Uptime Kuma, a program that watches servers; it also notices when the hub is dead |

## Set it up on the hub first

Every device reports only what it sees itself. The hub makes the backups, so **the hub** has to be able to write to you. This works only on the command line, on the hub. The window sets up the messages of the device you are sitting at, not those of the hub.

```bash
ssh blackup@hub.example.org
```

**Phone**

```bash
blackup notify set ntfy --generate-topic
blackup notify enable ntfy
blackup notify test ntfy
```

The first command shows a topic, a long secret name. In the ntfy app, subscribe to it on the server `https://ntfy.sh`. Treat it like a password: whoever knows it can read along. To the phone go only the title and the time, no file names. The titles do contain names of pools and devices.

**Email**

```bash
mkdir -m 700 -p ~/.blackup-secrets
( umask 077; cat > ~/.blackup-secrets/smtp-password )   # paste the password, Enter, Ctrl-D
blackup notify set mail --host smtp.example.org --user blackup@example.org \
  --password-file ~/.blackup-secrets/smtp-password \
  --from blackup@example.org --to you@example.org
blackup notify enable mail
blackup notify test mail
```

**Uptime Kuma**

In Kuma, create a monitor of the type "Push" and set its interval to 30 minutes. Copy its push URL.

```bash
( umask 077; cat > ~/.blackup-secrets/kuma-push-url )   # paste the URL, Enter, Ctrl-D
blackup notify set kuma --push-url-file ~/.blackup-secrets/kuma-push-url
blackup notify enable kuma
```

`blackup notify test` answers with `ok` for every way that works.

## The same for your own device, in the window

[Film: Get messages on your phone](https://blackup.app/films/en/messages-phone.mp4)

The film opens "Messages" and "Where messages go", and clicks "Change" at "Phone (ntfy)". "Generate topic" makes the secret name. Then "Send to the phone" is switched on, and "Send test" answers "Phone (ntfy): sent".

1. Open "Messages" and choose "Where messages go".
2. Click "Change" at "Phone (ntfy)", "Email" or "Monitor (Uptime Kuma)".
3. For the phone, click "Generate topic" and subscribe to the topic in the app. For the others, fill in the fields and click "Save". Passwords are not typed here: put each into a file only you can read, and enter the path of the file.
4. Turn the switch on. It takes effect at once.
5. Click "Send test" and check that the message arrives.

This is useful for a device without a hub, or to hear about a full disk on this device.

## What blackup reports

- A backup has been failing for more than 6 hours, or has a wrong setting
- A pool is suddenly empty or much smaller
- Less than 10 % of a disk is free
- Syncing has been paused for over 24 hours, or did not start again after a pause
- A hint: ignored files were [moved aside](ignored-files.md#when-you-delete-a-folder-with-ignored-files-in-it), because their folder was deleted or renamed on another device
- If you want: a device has not been seen for a long time. Turn it on per device: `blackup notify stale laptop 3d`

Each alarm is sent once, and "Resolved: …" when it is over. The limits are under "When something is reported", on the command line `blackup notify set --alarm-after 6h --disk-min-free 10% --remind 1d`.

## When you have seen a message

[Film: Acknowledge a message](https://blackup.app/films/en/messages-ack.mp4)

The film shows a message under "Now" and clicks "Acknowledge". It is marked "acknowledged" and no longer counts as something that needs you.

The message stays until its cause is gone, then it moves to "Earlier". On a device that is [connected to the hub](connect-to-hub.md) you also see the messages of the hub and can acknowledge them.

On the command line: `blackup notify status` shows open alarms with their IDs, `blackup notify ack <id>` acknowledges one.

## What can go wrong

- **"No channel is enabled."** It is set up but not switched on: `blackup notify enable ntfy`
- **"… is readable by others; run chmod 600 …"** Others on this computer could read the file with the password. Run the command that the message names.
- **The test says `FAILED`.** The reason stands next to it. For email it is usually the password, the server name, or the port: 587 with `--tls starttls`, or 465 with `--tls tls`.
- **"The settings for messages cannot be read. Nothing is sent."** The settings file is damaged. Set up the ways again.
- **No message arrives although the hub is off.** A hub that is off cannot write. Only Uptime Kuma notices that.
