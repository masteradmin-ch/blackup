# Joining does not finish

*Deutsch: [joining-does-not-finish.de.md](joining-does-not-finish.de.md)*

You need this when you have entered an invite code on a new device and the pool stays at "Joining", or shows "Not admitted".

Another device that is already in the pool has to let the new one in. It does this by itself, but it has to be on, and the code has to be right.

## "Joining": the new device is waiting

It has not reached any device of the pool yet.

1. Switch on a device that is already in the pool, and make sure blackup is running there and not paused.
2. Wait a few minutes. Joining finishes by itself, also hours later. You do not have to enter the code again.
3. If nothing happens although both are on, see [Devices do not find each other](devices-do-not-connect.md).

On the command line this state is called `waiting-for-member`.

## "Not admitted": the new device was turned away

It has reached a device, but was not let in. There are three reasons:

| Reason | What to do |
|---|---|
| The pool is closed | On a device in the pool: open the pool, choose the tab "Settings" and click "Open pool", or run `blackup pool open Documents`. The rest happens by itself, but it can take 10 minutes. |
| The code is old | It changes whenever a device is removed from the pool. Get a new one, see below. |
| It was tried with a wrong code just before | Wait 10 minutes. blackup then tries again by itself. |

To join with a new code:

1. On a device in the pool, open the pool and click "Invite a device", then "Copy code". Or run `blackup pool invite Documents`.
2. On the new device, leave the pool you could not join. In its tab "Settings", click "Leave pool". Or run `blackup pool leave Documents`. Your files stay.
3. Click "Add pool", then "Join with a code", and paste the new code. Or run `blackup pool join -`, paste the code and press Enter.

## It has joined, but there are no files

- **`sync-waiting`** on the command line: the device was let in and waits for the list of files. This ends by itself as soon as another device is online.
- **"Transferring":** the files are on their way. Large pools take time.

## Messages while entering the code

| Message | What to do |
|---|---|
| `invalid invite code: …` | A part is missing or there is something too much. The code begins with `BLK1-`. Copy it again, whole. |
| `this device is already in pool …` | Nothing to do. |
| `pool … is still known here (…); run 'blackup pool leave …' first` | Leave the old entry as the message says, then join again. |
| `a pool named … already exists on this device; choose another local name with --name` | `blackup pool join - --name Documents-2`. The name counts for this device only. |
| `… exists and is not empty; pass --path to join into it` | The folder already has files in it. If they are to become part of the pool, name the folder: `blackup pool join - --path /home/you/documents`. If not, choose another folder. |

## What can go wrong

- **You removed a device and it cannot come back.** That is intended: the old code no longer works. Invite it again with a new one.
- **You sent the code to the wrong person.** Close the pool at once. A closed pool lets nobody in, not even with the right code. If a stranger is already in, remove the device; that also renews the code. See [Devices in a pool](pool-devices.md).
