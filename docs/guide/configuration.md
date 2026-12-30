# config.json and environment

*Deutsch: [configuration.de.md](configuration.de.md)*

You need this page only for special cases, for example if port 22000 is taken or Syncthing lies in an unusual place. blackup works without any configuration, and most settings are in the window: [Settings of this device](device-settings.md).

## Change a setting in the file

The settings are in the text file `~/.config/blackup/config.json`. It may be missing. Then all defaults apply, and you create it.

1. Stop blackup. Otherwise it may overwrite your change:

   ```bash
   systemctl --user stop blackup
   ```

2. Open the file in an editor, for example with `nano ~/.config/blackup/config.json`, and change it. Keep what is already there. An example:

   ```json
   {
     "device_name": "laptop",
     "syncthing_path": "/home/you/programs/syncthing",
     "default_pool_dir": "/home/you/sync"
   }
   ```

3. Start blackup again and check it:

   ```bash
   systemctl --user start blackup
   blackup status
   ```

Between two entries there is a comma, after the last one there is none. A setting that is missing has its default value. Folders need the full path: write `/home/you/sync`, not `~/sync`.

## Settings

| Name | Default | Meaning |
|---|---|---|
| `device_name` | name of the computer | the name the other devices show; easier with `blackup device name <name>` |
| `syncthing_path` | `syncthing` | the Syncthing program, version 2 or newer. Enter the full path if blackup does not find it |
| `listen_addresses` | `["default"]` | where this device waits for connections. The default is port 22000, plus relay servers |
| `announce_addresses` | none | fixed addresses that this device tells the others; easier with `blackup device addresses set …` |
| `peer_addresses` | none | for one device ID, the only addresses at which that device is looked for, for example `{"<device-id>": ["tcp://203.0.113.5:22000"]}` |
| `disable_global_discovery` | `false` | with `true`: do not ask the public servers of the Syncthing project where the other devices are |
| `disable_local_discovery` | `false` | with `true`: do not look for devices in the local network, and do not announce this one there |
| `disable_relays` | `false` | with `true`: never connect through relay servers |
| `disable_nat` | `false` | with `true`: do not ask the router to open a port |
| `default_pool_dir` | `~/blackup` | where a pool goes if you join without naming a folder |
| `restore_dir` | `~/blackup-restore` | where `blackup pool restore` puts files if you do not say |
| `borg_path` | `borg` | the borg program for backups, normally needed only on the hub |
| `ssh_path` | `ssh` | the ssh program for backups and for asking the hub |
| `update_check` | `true` | look for a new version once a day; easier with `blackup update --auto-check on\|off` |

### Another port

If port 22000 is taken, for example by your own Syncthing, this sets port 22100. The last part keeps the connection through relay servers:

```json
{
  "listen_addresses": ["tcp://:22100", "quic://:22100", "dynamic+https://relays.syncthing.net/endpoint"]
}
```

### Times

These settings exist for the tests of blackup. Leave them alone unless you know why. All values are seconds.

| Name | Default | Meaning |
|---|---|---|
| `reconcile_interval_s` | 30 | how often blackup compares its pools with Syncthing |
| `fs_watcher_delay_s` | 10 | how long Syncthing waits after a change before it looks at the folder |
| `reconnect_interval_s` | set by Syncthing | how often a lost connection is tried again |
| `join_probe_timeout_s` | 60 | how long a device waits for the code of a device that wants to join |
| `join_ban_s` | 600 | how long a device with a wrong code is blocked |
| `join_reject_after_s` | 120 | after this time without admission, joining counts as rejected |
| `leave_notify_timeout_s` | 604800 (7 days) | how long a leaving device waits until another one knows about it |
| `removal_notice_s` | 604800 (7 days) | how long an unconfirmed removal stays provisional |
| `stats_interval_s` | 60 | how often traffic is measured |
| `backup_tick_s` | 60 | how often blackup checks whether a backup is due |
| `notify_tick_s` | 60 | how often alarms are checked and sent |

## Environment variables

These are values that a program is given when it starts.

| Name | Effect |
|---|---|
| `BLACKUP_HOME` | puts everything that belongs to blackup into one folder, for tests or a second, independent blackup |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME` | move `~/.config` and `~/.local/state`; without effect if `BLACKUP_HOME` is set |
| `XDG_RUNTIME_DIR` | the folder with the file `blackup.sock`, through which the window and the command line talk to blackup |
| `BLACKUP_LOG_LEVEL=debug` | more detail in the log |

The window, the command line and the program in the background must all see the same `BLACKUP_HOME`. Otherwise you read "blackup daemon is not running", although it runs. How blackup looks for `blackup.sock` in detail: [Environment variables](../operation.md#33-environment-variables). Which file lies where: [Files and folders](files-and-folders.md).

To set a variable for the program in the background, run `systemctl --user edit blackup`, add these lines, save, and run `systemctl --user restart blackup`:

```ini
[Service]
Environment=BLACKUP_LOG_LEVEL=debug
```

## What can go wrong

- **blackup no longer starts.** Look at the reason: `journalctl --user -u blackup -n 20`. `unknown field` means that a name is misspelled. `invalid character` means that a comma or a quotation mark is missing or too many. `must be an absolute path` means that a folder begins with `~`.
- **Your change is gone.** blackup was running while you changed the file. Stop it first.
- **Syncthing is not found, although it is installed.** In the background, blackup looks in fewer folders than your terminal. Enter the full path as `syncthing_path`. `which syncthing` prints it.
- **You do not use systemd.** Then `systemctl` does not work. Stop and start blackup as described in [Other ways to install](other-ways-to-install.md#without-systemd).
