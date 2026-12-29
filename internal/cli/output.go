package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// out prints v as JSON with --json, otherwise calls text.
func (a *App) out(v any, text func(io.Writer)) error {
	if a.json {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text(a.Stdout)
	return nil
}

// escapeControl quotes s with strconv.Quote if it contains a control
// character (C0 or C1, e.g. U+009B CSI on some terminals) or a Unicode
// format character (category Cf, e.g. U+202E right-to-left override), so
// that a path or remote-supplied device name cannot mangle the terminal,
// spoof its displayed content, or masquerade as extra table columns. This is
// the same predicate pool.validateName uses to reject such names at the
// source; escapeControl additionally covers values that are not
// server-validated, such as filesystem paths. Values that are validated
// server-side (such as pool names) are printed as-is and never need this.
func escapeControl(s string) string {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return strconv.Quote(s)
		}
	}
	return s
}

// escapeError is escapeControl for a message that may have several lines.
func escapeError(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = escapeControl(l)
	}
	return strings.Join(lines, "\n")
}

// nonNil turns a nil slice into an empty one so it marshals to JSON as []
// instead of null (a nil slice from e.g. RemoveIgnores or a device without
// pools is a normal, non-error result, not a missing value).
func nonNil[T any](p []T) []T {
	if p == nil {
		return []T{}
	}
	return p
}

// nonNilPools is nonNil for a pool list and each pool's members (a daemon
// before API level 5 sends none).
func nonNilPools(ps []model.PoolSummary) []model.PoolSummary {
	ps = nonNil(ps)
	for i := range ps {
		ps[i].MemberList = nonNilMembers(ps[i].MemberList)
	}
	return ps
}

// nonNilMembers is nonNil for a member list and each member's addresses.
func nonNilMembers(ms []model.MemberView) []model.MemberView {
	ms = nonNil(ms)
	for i := range ms {
		ms[i].Addresses = nonNil(ms[i].Addresses)
	}
	return ms
}

func synced(p model.PoolSummary) string {
	if p.Status != "member" || unheard(p) {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", math.Floor(p.Completion)) // never show 100% before it is
}

// unheard: Syncthing does not run or did not answer, so nobody knows what is
// synced; the zeros of the summary would read like missing data.
func unheard(p model.PoolSummary) bool { return p.State == "paused" || p.State == "unknown" }

// upToDate is "k/n": k of the n other members have everything; "-" if the
// pool is not member or has no other members, or nobody knows.
func upToDate(p model.PoolSummary) string {
	if p.Status != "member" || p.OtherMembers == 0 || unheard(p) {
		return "-"
	}
	return fmt.Sprintf("%d/%d", p.MembersSynced, p.OtherMembers)
}

// humanBytes formats n with SI units (1 kB = 1000 B).
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for q := n / unit; q >= unit; q /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

// lastSeen is "now" for a connected member, "never" for one never seen,
// else the local time it was last seen.
func lastSeen(m model.MemberView) string {
	switch {
	case m.Online:
		return "now"
	case m.LastSeen == nil:
		return "never"
	}
	return localMinute(*m.LastSeen)
}

// lastSynced is "never" if the member was never seen connected and in sync,
// else the local time it last was.
func lastSynced(m model.MemberView) string {
	if m.LastSynced == nil {
		return "never"
	}
	return localMinute(*m.LastSynced)
}

// localMinute formats t in local time to the minute.
func localMinute(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// syncState tells whether another member has everything, as this device
// last knew it; "?" if unknown.
func syncState(m model.MemberView) string {
	switch {
	case m.Completion == nil:
		return "?"
	case *m.Completion >= 100:
		return "up to date"
	}
	return fmt.Sprintf("missing %d files (%s)", m.NeedFiles, humanBytes(m.NeedBytes))
}

// displayName is a device's name, or its short ID if it has none.
func displayName(name, dev string) string {
	if name == "" {
		return shortID(dev)
	}
	return name
}

// shortID is the first block of a device ID.
func shortID(dev string) string {
	if len(dev) > 7 {
		return dev[:7]
	}
	return dev
}

func poolTable(w io.Writer, pools []model.PoolSummary) {
	if len(pools) == 0 {
		fmt.Fprintln(w, "No pools yet. Create one with: blackup pool create <name> --path <dir>")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATUS\tSTATE\tMEMBERS\tONLINE\tSYNCED\tUP-TO-DATE\tPATH")
	for _, p := range pools {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\t%s\t%s\n", p.Name, p.Status, p.State, p.Members, p.Online, synced(p), upToDate(p), escapeControl(p.Path))
	}
	tw.Flush()
	poolErrors(w, pools)
}

// poolErrors prints one line per pool with an error below the pool table;
// details: blackup pool show <pool>.
func poolErrors(w io.Writer, pools []model.PoolSummary) {
	header := false
	for _, p := range pools {
		if p.Error == "" {
			continue
		}
		if !header {
			fmt.Fprintln(w, "\nProblems:")
			header = true
		}
		fmt.Fprintf(w, "  %s: %s\n", p.Name, escapeControl(p.Error))
	}
}

func printStatus(w io.Writer, sv model.StatusView) {
	fmt.Fprintf(w, "Device:    %s (%s)\n", sv.DeviceName, sv.DeviceID)
	fmt.Fprintf(w, "Version:   %s\n", sv.Version)
	st := sv.Syncthing
	state := "not running"
	if st.Running {
		state = fmt.Sprintf("running (pid %d)", st.PID)
	}
	if sv.Change == model.PauseStarting {
		state = "starting"
	}
	if sv.Paused && !st.Running {
		fmt.Fprintf(w, "Syncthing: %s stopped while paused\n", st.Version)
	} else {
		fmt.Fprintf(w, "Syncthing: %s %s, %d restart(s)\n", st.Version, state, st.Restarts)
	}
	if st.LastError != "" {
		fmt.Fprintf(w, "           last error: %s\n", escapeControl(st.LastError))
	}
	fmt.Fprintln(w)
	poolTable(w, sv.Pools)
}

func printDetail(w io.Writer, d model.PoolDetail) {
	join := "open (devices with the invite code can join)"
	if !d.Open {
		join = "closed (nobody can join)"
	}
	fmt.Fprintf(w, "Pool:      %s (id %s)\n", d.Name, d.ID)
	fmt.Fprintf(w, "Path:      %s\n", escapeControl(d.Path))
	if unheard(d.PoolSummary) {
		fmt.Fprintf(w, "Status:    %s, %s\n", d.Status, d.State)
	} else {
		fmt.Fprintf(w, "Status:    %s, %s, %s synced\n", d.Status, d.State, synced(d.PoolSummary))
	}
	if d.Error != "" {
		fmt.Fprintf(w, "Error:     %s\n", escapeControl(d.Error))
	}
	fmt.Fprintf(w, "Joining:   %s\n", join)
	fmt.Fprintf(w, "Members:   %d (%d online)\n", d.Members, d.Online)
	conflicts := filesText(d.ConflictFiles)
	if d.ConflictFiles == 0 && d.Conflicts > 0 { // a daemon before API level 4 counts only the versions
		conflicts = countText(d.Conflicts, "other version")
	}
	fmt.Fprintf(w, "Conflicts: %s\n", conflicts)
	fmt.Fprintf(w, "Ignores:   %d patterns (blackup pool ignores %s)\n", len(d.Ignores), d.Name)
	fmt.Fprintf(w, "Versions:  %s (blackup pool set %s --keep-versions …)\n\n", keepText(d.KeepVersionsS), d.Name)
	memberTable(w, d.MemberList)
	for _, m := range d.MemberList {
		if !m.Self && len(m.Addresses) > 0 {
			fmt.Fprintf(w, "  %s address: %s\n", escapeControl(m.Name), escapeControl(strings.Join(m.Addresses, " ")))
		}
	}
	for _, m := range d.MemberList {
		if !m.Self && m.Completion != nil && *m.Completion < 100 && m.NeedFiles > 0 {
			fmt.Fprintf(w, "%s is missing %d files – see: blackup pool pending %s --device %s\n",
				escapeControl(m.Name), m.NeedFiles, d.Name, shortID(m.Device))
		}
	}
}

// memberTable lists a pool's members with their sync state as this device
// knows it (pool show, pool stats).
func memberTable(w io.Writer, members []model.MemberView) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE\tNAME\tONLINE\tLAST SEEN\tLAST SYNCED\tSYNC")
	for _, m := range members {
		if m.Self {
			fmt.Fprintf(tw, "%s\t%s\t(this device)\t\t-\t\n", shortID(m.Device), escapeControl(m.Name))
			continue
		}
		online := "no"
		if m.Online {
			online = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", shortID(m.Device), escapeControl(m.Name), online, lastSeen(m), lastSynced(m), syncState(m))
	}
	tw.Flush()
}
