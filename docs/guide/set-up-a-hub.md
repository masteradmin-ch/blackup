# Set up a hub

*Deutsch: [set-up-a-hub.de.md](set-up-a-hub.de.md)*

You need this once, when you have decided for a hub. At the end one pool is on it. Read [Do I need a hub?](need-a-hub.md) first: the hub can read everything in its pools.

This works only on the command line. The window has no button for it.

## Before you start

On **your computer** you need:

- blackup with at least one pool, see [Your first pool](first-pool.md)
- `git`, `make`, `curl` and Go 1.26 or newer (the language blackup is written in)
- an SSH key of the type ed25519 or RSA. SSH is the encrypted way to log in to another computer. `ls ~/.ssh/*.pub` shows the keys you have; `ssh-keygen -t ed25519` makes one.

On **the hub** you need Linux (64-bit Intel or AMD) with systemd and Python 3, and an account that may use `sudo` without a password. In the examples this account is `admin@hub.example.org`. Replace that with your own.

Log in once by hand, so that your computer knows the hub:

```bash
ssh admin@hub.example.org
```

## Set it up

All commands run on your computer.

1. Get blackup's scripts, in the version you use:

   ```bash
   git clone https://github.com/masteradmin-ch/blackup
   cd blackup
   git checkout v0.8.0
   ```

2. Create an account for blackup on the hub. It is called `blackup`, has no password and no special rights:

   ```bash
   scripts/hub/create-service-user.sh admin@hub.example.org
   ```

3. Install blackup on the hub and give the device a name:

   ```bash
   scripts/hub/setup.sh blackup@hub.example.org --name home-server
   ```

   At the end you see the version, the addresses of the hub and whether it can be reached. Write this command down: you need it again for every update. Since version 0.8.1 the hub keeps its name if you leave `--name` out then.

4. If your provider has its own firewall, open port 22000 there, for TCP and UDP. The scripts cannot do that.

5. Put a pool on the hub. This makes an invite code and passes it on without showing it:

   ```bash
   blackup pool invite Documents | scripts/hub/join.sh blackup@hub.example.org
   ```

   Repeat this line for every pool that should be on the hub. The pool must be open for new devices.

## Check that it works

```bash
blackup pool show Documents
```

`home-server` appears in the list of devices. The column `SYNC` shows when it has everything. In the window you see the same in the overview: the hub is "Up to date" once all files have arrived. That can take hours for a large pool.

On the hub the files lie in `/home/blackup/blackup/Documents`.

## What can go wrong

- **`create-service-user.sh` stops because of `sudo`.** The admin account must be allowed to use `sudo` without a password. You can take this right away again afterwards.
- **"Permission denied (publickey)"** The hub does not accept your key. Run step 2 again and name the key: `--key ~/.ssh/id_ed25519.pub`. It must be the file that ends in `.pub`.
- **A warning says that the port cannot be reached.** Usually it is the provider's firewall, see step 4. The hub works anyway, but slower, through relay servers.
- **The hub does not appear in the pool.** Open the pool for new devices and run step 5 again. See [Joining does not finish](joining-does-not-finish.md).
- **You want to look before anything happens.** All scripts in `scripts/hub` know `--dry-run`: they show what they would do.

Next: [Turn on backups](turn-on-backups.md). Every option is described in [The hub, in full](../hub.md).
