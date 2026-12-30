# When backups run and how long they stay

*Deutsch: [backup-schedule.de.md](backup-schedule.de.md)*

You need this when you want backups more often, want to keep them longer, or run out of storage space.

You do not have to change anything. Without changes the hub backs up a pool one minute after the last change, at least every 6 hours while there are changes, and not at all when nothing has changed.

## The settings

| In the window | On the command line | Default | Meaning |
|---|---|---|---|
| "Wait after the last change" | `--quiet` | 1 minute | how long it must be quiet before a backup starts |
| "Back up at least every" | `--max-interval` | 6 hours | a backup runs after this time even if files keep changing |
| "Keep all backups of the last" | `--keep-within` | 2 days | no backup from this time is deleted |
| "Daily backups to keep" | `--keep-daily` | 7 | one per day, for this many days |
| "Weekly backups to keep" | `--keep-weekly` | 4 | one per week |
| "Monthly backups to keep" | `--keep-monthly` | 12 | one per month |
| "Shrink guard (%)" | `--shrink-guard` | 50 | see below |

**Shrink guard:** if a pool suddenly has fewer than half of its files, something may be wrong. The hub then makes the backup but deletes no old ones, and raises an alarm, until you confirm that it was intended. If the pool is completely empty, it makes no backup at all.

Backups take less space than you might think. What is the same in several of them is stored once.

## In the window

[Film: Change the backup settings of a pool](https://blackup.app/films/en/hub-settings.mp4)

The film opens "Hub & backup" and clicks "Backup settings" at a pool. "Daily backups to keep" is set to 14 and saved. The message "Saved on the hub." confirms it.

The hub must allow this first. Do it once, on the hub:

```bash
ssh blackup@hub.example.org
blackup backup remote-settings allow
```

Then, on a device that is [connected to the hub](connect-to-hub.md):

1. Open "Hub & backup".
2. Click "Backup settings" at the pool.
3. Change the values. Next to each field you see what is allowed, for example "at least" 7 daily backups.
4. Click "Save backup settings".

The limits protect you: a stolen or broken device cannot shorten the backups to nothing. The hub reports every change as a message. To set your own limits, add them to `allow`, for example `--min-keep-daily 14`. `blackup backup remote-settings deny` turns the permission off again.

## On the command line

On the hub, without limits:

```bash
blackup backup set --keep-daily 14                # for all pools
blackup backup set Documents --max-interval 2h    # only for this pool
blackup backup set Documents --reset              # this pool follows the general values again
```

From another device, if the hub allows it:

```bash
blackup backup set Documents --via-hub --keep-daily 14
```

A backup right now, on the hub: `blackup backup run Documents`

## What can go wrong

- **"These settings can only be changed on the hub (blackup backup remote-settings allow)."** The hub does not allow changes from other devices. Allow them as shown above.
- **A value is refused.** It is outside the limits. Change it on the hub, or change the limits there.
- **"Needs a look"** The shrink guard has stopped something. If the files are missing by mistake, [bring them back](earlier-day.md) first. If it was intended, run on the hub: `blackup backup run Documents --accept-shrink`
- **Fewer backups than expected.** Lowering a number deletes the surplus backups with the next backup. They cannot be brought back.
- **No backups while the hub is paused.** They follow after it resumes.
