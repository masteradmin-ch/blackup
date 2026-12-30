# Turn on backups

*Deutsch: [turn-on-backups.de.md](turn-on-backups.de.md)*

You need this once per hub, and one step again for every new pool. At the end there is a first backup, and both keys are in your password manager.

The hub makes the backups with a program called borg. They are encrypted before they leave the hub. blackup is only tested with a **Hetzner Storage Box** as the place for them.

## The keys: read this first

You will see two secrets, each only once:

| | How many | What for |
|---|---|---|
| Passphrase | one per hub | You need it to read any backup without the hub. |
| Paper key | one per pool | You need it, together with the passphrase, if the key stored with the backup is damaged. |

The hub knows both. But if the hub is gone, **the backup is worthless without these keys**. Nobody can get them back for you. Have your password manager open before you start.

## Before you start

- You have a [hub](set-up-a-hub.md) with at least one pool.
- You have a Hetzner Storage Box and know the password of its main account.
- In Hetzner's console you have created a sub-account with SSH access and "external reachability", and a base directory for it. The sub-account's name looks like `u000000-sub1`. In the examples the base directory is `backups`.

## Set it up

1. On your computer, in the folder with blackup's scripts, in a normal terminal window:

   ```bash
   scripts/hub/backup-setup.sh blackup@hub.example.org --storagebox u000000-sub1 --subdir backups
   ```

2. The script shows fingerprints, a kind of ID card of the Storage Box, and asks "Do these match the fingerprints Hetzner publishes? [y/N]". Compare them with the ones in Hetzner's documentation for Storage Boxes. Type `y` only if they match.
3. Type the password of the main account when asked. It is used once and not stored.
4. The script shows the **passphrase**. Copy it to your password manager now. It is not shown again.
5. Log in to the hub and turn on the backup for a pool:

   ```bash
   ssh blackup@hub.example.org
   blackup backup enable Documents
   ```

6. The command shows the **paper key** of this pool. Copy it to your password manager as well.

Repeat steps 5 and 6 for every pool. A new pool has no backup until you do.

## Check that it works

Still on the hub:

```bash
blackup backup run Documents
blackup backup status
```

The first command waits until the backup is done. The first backup of a large pool can take hours. Then the status is `OK`:

```
POOL       STATE  LAST SUCCESS  NEXT       ARCHIVES  SIZE (dedup)
Documents  OK     today 20:58   on change  1         1.3 kB
```

From now on the hub backs up by itself. Do two more things soon: [get told when something is wrong](alerts.md), and try the [emergency](emergency.md) once while nothing is on fire.

## What can go wrong

- **You missed the paper key.** On the hub: `eval "$(blackup backup env Documents)" && borg key export --paper`
- **You missed the passphrase.** While the hub exists, it is in the file `~/.local/state/blackup/backup/passphrase` on the hub.
- **The script stops because the base directory does not exist.** Check the spelling of `--subdir` and create the directory in Hetzner's console.
- **`CONFIG ERROR` in the status.** The Storage Box refuses the hub, or a setting is wrong. The reason is below the table. After fixing it, run `blackup backup run Documents`.
- **"login to the main account … failed"** The password was wrong. It is the one of the main account, not of the sub-account. Run the script again.

All details: [The hub, in full](../hub.md#81-setting-up-on-the-hub).
