package notify

import (
	"fmt"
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
			out[key] = model.AlarmCondition{Severity: model.SeverityAlarm, Title: title,
				Text: fmt.Sprintf("less than %d%% free on the filesystem of %s", minFreePct, p)}
		}
	}
	return out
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
				Text:  lastSeenText(now.Sub(*d.LastSeen)), Since: *d.LastSeen}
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
