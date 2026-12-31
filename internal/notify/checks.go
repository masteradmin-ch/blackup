package notify

import (
	"fmt"
	"strconv"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// Disk is the space of the filesystem a path lives on.
type Disk struct {
	Free  uint64
	Total uint64
	ID    string // same for paths on the same filesystem
}

// diskHysteresisPct is how many percentage points above the minimum the free
// space must be before a disk alarm resolves, so that free space hovering
// around the minimum does not raise and resolve an alarm every minute.
const diskHysteresisPct = 2

// DiskConditions raises one alarm per filesystem with less than minFreePct
// free (0 = off; spec §6.5). An alarm in active (its key is raised now)
// stands until at least minFreePct+2 % are free (capped at 100). The key is
// "disk:<ID>". The title names only the device (it goes to ntfy, which gets
// no paths, security review L3); the text names the first path on that
// filesystem. The text never changes while the alarm stands, so a check
// every minute writes nothing to the alarm log. Paths that cannot be
// checked are skipped.
func DiskConditions(device string, paths []string, minFreePct int, active map[string]bool, stat func(string) (Disk, error)) map[string]model.AlarmCondition {
	out := map[string]model.AlarmCondition{}
	if minFreePct <= 0 {
		return out
	}
	title := "Low disk space"
	if device != "" {
		title += " on " + device
	}
	seen := map[string]bool{}
	for _, p := range paths {
		d, err := stat(p)
		if err != nil || d.Total == 0 || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		key, limit := "disk:"+d.ID, minFreePct
		if active[key] {
			limit = min(minFreePct+diskHysteresisPct, 100)
		}
		if d.Free*100 < uint64(limit)*d.Total {
			out[key] = model.AlarmCondition{Severity: model.SeverityAlarm, Title: title, Code: model.AlarmDiskLow, Args: deviceArgs(device),
				Text: fmt.Sprintf("less than %d%% free on the filesystem of %s", minFreePct, p)}
		}
	}
	return out
}

// deviceArgs are the arguments of an alarm whose title names this device.
func deviceArgs(device string) map[string]string {
	if device == "" {
		return nil
	}
	return map[string]string{"device": device}
}

// plural writes n units in words ("1 day", "14 days").
func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// durText writes a stale limit in words ("14 days", "1 hour").
func durText(s int) string {
	switch {
	case s%86400 == 0:
		return plural(s/86400, "day")
	case s%3600 == 0:
		return plural(s/3600, "hour")
	}
	return (time.Duration(s) * time.Second).String()
}

// StaleConditions hints at devices not seen for longer than configured
// (spec §6.1); never for online or never-seen devices.
func StaleConditions(devs []model.SeenDevice, stale map[string]int, now time.Time) map[string]model.AlarmCondition {
	out := map[string]model.AlarmCondition{}
	for _, d := range devs {
		limit := stale[d.Device]
		if limit <= 0 || d.Online || d.LastSeen == nil {
			continue
		}
		if now.Sub(*d.LastSeen) >= time.Duration(limit)*time.Second {
			// when it was last seen is the start, shown by each reader in
			// its own time zone (G13); the text gives the age for readers
			// without Since (older clients)
			out["stale:"+d.Device] = model.AlarmCondition{Severity: model.SeverityHint,
				Title: fmt.Sprintf("%s has not been seen for over %s", d.Name, durText(limit)),
				Text:  lastSeenText(now.Sub(*d.LastSeen)), Since: *d.LastSeen,
				Code: model.AlarmDeviceStale, Args: map[string]string{"device": d.Name, "duration": strconv.Itoa(limit)}}
		}
	}
	return out
}

// lastSeenText says how long ago a device was last seen, in whole hours
// below a day, else whole days. It changes at most hourly on the first day,
// then daily, so the hint's text (an alarm-log update when it changes) stays
// quiet.
func lastSeenText(d time.Duration) string {
	switch {
	case d < time.Hour:
		return "last seen less than an hour ago"
	case d < 24*time.Hour:
		return "last seen " + plural(int(d/time.Hour), "hour") + " ago"
	}
	return "last seen " + plural(int(d/(24*time.Hour)), "day") + " ago"
}

const (
	// pauseAlarmAfter is how long a pause may last before it is an alarm.
	pauseAlarmAfter = 24 * time.Hour
	// startAlarmAfter is how long Syncthing may take to come back after a
	// pause before that is an alarm.
	startAlarmAfter = 10 * time.Minute
	// staleGrace is how long after a pause nobody counts as not seen: the
	// others need time to connect again.
	staleGrace = 10 * time.Minute
)

// PauseConditions raises an alarm for a pause older than a day (v0.7.0 spec
// §6.1), so it is not forgotten, also on a device without a GUI, and one for
// a Syncthing that has not come back since resumed, when the pause ended. The
// texts never change and leave out why Syncthing does not start: they go to
// the outside. The start is Since. Both stay (active) until syncing really
// goes on; pausing again repairs nothing.
func PauseConditions(device string, p model.PauseView, resumed time.Time, active map[string]model.AlarmCondition, now time.Time) map[string]model.AlarmCondition {
	out := map[string]model.AlarmCondition{}
	if !p.Paused && p.Change == "" {
		return out
	}
	const long, stuck = "pause:device", "pause:syncthing"
	title := "Syncing"
	if device != "" {
		title += " on " + device
	}
	if p.Paused && p.Since != nil && now.Sub(*p.Since) >= pauseAlarmAfter {
		out[long] = model.AlarmCondition{Severity: model.SeverityAlarm, Title: title + " has been paused for over 24 hours",
			Text: "Resume it in blackup or with 'blackup resume'.", Since: *p.Since,
			Code: model.AlarmPausedLong, Args: deviceArgs(device)}
	}
	if !p.Paused && now.Sub(resumed) >= startAlarmAfter {
		out[stuck] = model.AlarmCondition{Severity: model.SeverityAlarm, Title: title + " has not started again after a pause",
			Text: "Syncthing does not run, so nothing is synced. See 'blackup status'.", Since: resumed,
			Code: model.AlarmPauseStuck, Args: deviceArgs(device)}
	}
	for key, code := range map[string]string{long: model.AlarmPausedLong, stuck: model.AlarmPauseStuck} {
		if a, ok := active[key]; ok {
			a.Code, a.Args = code, deviceArgs(device) // one raised before v0.8.1 has none
			out[key] = a                              // with its first Since
		}
	}
	return out
}
