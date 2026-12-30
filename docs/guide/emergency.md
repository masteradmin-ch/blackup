# Emergency: files without blackup

*Deutsch: [emergency.de.md](emergency.de.md)*

You need this when the hub is gone and you have to get your files out of the backup, on any Linux computer and without blackup.

**First check whether you need it.** Every other device in the pool has all files as well. This page is for the case that they are gone too, or that you need an older state.

Try it once while everything works. It takes a few minutes, and then you know that your keys are right.

## What you need

- the **passphrase** from your password manager
- the name of the Storage Box sub-account, such as `u000000-sub1`
- the password of the main account of the Storage Box
- a Linux computer (64-bit Intel or AMD) with enough space

Without the passphrase the backup cannot be read, by anyone.

## Get to the backup

1. Download borg, the program that wrote the backup. Take version 1.4.5: other versions, such as the one of your Linux, may not fit.

   ```bash
   curl -fLo borg https://github.com/borgbackup/borg/releases/download/1.4.5/borg-linux-glibc231-x86_64
   sha256sum borg
   chmod +x borg
   ```

   The checksum must be `c8457f70660064d0f45b38283ab4cc65b342970012013201d3aec713a75898fb`.

2. Make a key for the Storage Box, without a password on it:

   ```bash
   ssh-keygen -t ed25519 -f ~/.ssh/rescue -N ''
   ```

3. Add this key to the sub-account. `backups` is its base directory; replace it with yours. `sftp` asks for the password of the main account. The keys that are already in the file stay:

   ```bash
   sftp -P 23 u000000@u000000.your-storagebox.de
   get backups/.ssh/authorized_keys
   exit
   (echo; cat ~/.ssh/rescue.pub) >> authorized_keys
   sftp -P 23 u000000@u000000.your-storagebox.de
   put authorized_keys backups/.ssh/authorized_keys
   chmod 600 backups/.ssh/authorized_keys
   exit
   ```

4. See which pools there are. Each folder is one pool; its name is the pool's ID, not the name you know:

   ```bash
   ssh -p 23 -i ~/.ssh/rescue u000000-sub1@u000000-sub1.your-storagebox.de ls blackup
   ```

5. Tell borg where to look. Replace `<pool-id>` with one of the folder names:

   ```bash
   export BORG_RSH='ssh -i ~/.ssh/rescue'
   export BORG_REMOTE_PATH=borg-1.4
   export BORG_REPO='ssh://u000000-sub1@u000000-sub1.your-storagebox.de:23/./blackup/<pool-id>'
   read -rs BORG_PASSPHRASE && export BORG_PASSPHRASE     # paste the passphrase, Enter; nothing is shown
   ./borg list
   ```

   You see one line per backup. Each begins with the name of the pool, then the date. If it is the wrong pool, take the next folder.

## Get the files out

borg writes into the folder you are in. So make a new one first:

```bash
mkdir rescued && cd rescued
../borg list ::Documents-2026-12-20T09:41:00Z                       # what is in it?
../borg extract ::Documents-2026-12-20T09:41:00Z "Trip to Norway"   # only this folder
../borg extract ::Documents-2026-12-20T09:41:00Z                    # or everything
```

`borg extract` changes nothing in the backup.

When the files are safe, delete the key `rescue` from `authorized_keys` on the Storage Box again.

## If the hub still runs

Then it is shorter, because the hub has borg and the keys:

```bash
ssh blackup@hub.example.org
eval "$(blackup backup env Documents)"
borg list
mkdir ~/rescued && cd ~/rescued && borg extract ::Documents-2026-12-20T09:41:00Z
```

## What can go wrong

- **"Passphrase supplied in … is incorrect."** Paste it again, without a space before or after it. Each hub has its own passphrase.
- **borg cannot read the key of the repository.** Only then do you need the paper key: `./borg key import --paper "$BORG_REPO"`, then type it in line by line.
- **A new hub is to continue the old backups.** blackup has no command for that. Set up the new hub with an empty base directory, and keep the old backups until you no longer need them.
- **"Failed to create/acquire the lock"** Something else is using the backup, for example the hub. Wait until it has finished.

More about borg on the hub: [Backup, in full](../backup.md#7-emergencies-using-borg-directly).
