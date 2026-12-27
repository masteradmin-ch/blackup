package notify

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestDiskConditions(t *testing.T) {
	stat := func(p string) (Disk, error) {
		switch p {
		case "/full", "/full/sub":
			return Disk{Free: 5, Total: 100, ID: "fs1"}, nil
		case "/ok":
			return Disk{Free: 50, Total: 100, ID: "fs2"}, nil
		}
		return Disk{}, errors.New("no")
	}
	got := DiskConditions("hub", []string{"/full", "/full/sub", "/ok", "/gone"}, 10, nil, stat)
	c, ok := got["disk:fs1"]
	// the title goes to ntfy: no path in it (security review L3)
	if len(got) != 1 || !ok || c.Title != "Low disk space on hub" || c.Severity != model.SeverityAlarm {
		t.Fatalf("%+v", got)
	}
	if c.Text != "less than 10% free on the filesystem of /full" {
		t.Fatalf("%q", c.Text)
	}
	if len(DiskConditions("hub", []string{"/full"}, 0, nil, stat)) != 0 {
		t.Fatal("0% means off")
	}
	if c := DiskConditions("", []string{"/full"}, 10, nil, stat)["disk:fs1"]; c.Title != "Low disk space" {
		t.Fatalf("without a device name: %q", c.Title)
	}
}

func TestDiskConditionsBoundary(t *testing.T) {
	stat := func(string) (Disk, error) { return Disk{Free: 10, Total: 100, ID: "fs"}, nil }
	if len(DiskConditions("hub", []string{"/x"}, 10, nil, stat)) != 0 {
		t.Fatal("exactly the minimum is still enough")
	}
	if len(DiskConditions("hub", []string{"/x"}, 11, nil, stat)) != 1 {
		t.Fatal("below the minimum is an alarm")
	}
	zero := func(string) (Disk, error) { return Disk{ID: "fs"}, nil }
	if len(DiskConditions("hub", []string{"/x"}, 10, nil, zero)) != 0 {
		t.Fatal("a filesystem without size (e.g. proc) is skipped")
	}
}

// An active disk alarm resolves only at disk_min_free + 2 points, so free
// space hovering around the minimum does not flap.
func TestDiskConditionsHysteresis(t *testing.T) {
	free := uint64(9)
	stat := func(string) (Disk, error) { return Disk{Free: free, Total: 100, ID: "fs"}, nil }
	active := map[string]bool{}
	var states []bool
	for _, f := range []uint64{9, 10, 11, 9, 11, 12, 11, 10, 9} {
		free = f
		got := DiskConditions("hub", []string{"/x"}, 10, active, stat)
		_, on := got["disk:fs"]
		states = append(states, on)
		active = map[string]bool{}
		for k := range got {
			active[k] = true
		}
	}
	want := []bool{true, true, true, true, true, false, false, false, true}
	if !slices.Equal(states, want) {
		t.Fatalf("%v, want %v", states, want)
	}
}

func TestStaleConditions(t *testing.T) {
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	old := now.Add(-15 * 24 * time.Hour)
	recent := now.Add(-time.Hour)
	devs := []model.SeenDevice{
		{Device: "LAP", Name: "lap", LastSeen: &old},
		{Device: "PC", Name: "pc", LastSeen: &old, Online: true},
		{Device: "NEW", Name: "new"},
		{Device: "VM", Name: "vm", LastSeen: &recent},
		{Device: "OFF", Name: "off", LastSeen: &old},
	}
	got := StaleConditions(devs, map[string]int{"LAP": 14 * 86400, "PC": 86400, "NEW": 86400, "VM": 86400}, now)
	c, ok := got["stale:LAP"]
	if len(got) != 1 || !ok || c.Severity != model.SeverityHint || c.Title != "lap has not been seen for over 14 days" {
		t.Fatalf("%+v", got)
	}
	// G13: when it was last seen is the start of the hint, a field each
	// reader shows in its own time zone; the text says it as an age only
	// (older readers have no Since)
	if c.Text != "last seen 15 days ago" || !c.Since.Equal(old) {
		t.Fatalf("%+v", c)
	}
}

func TestLastSeenText(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Hour: "last seen 1 hour ago", 2*time.Hour - time.Second: "last seen 1 hour ago", 23*time.Hour + 59*time.Minute: "last seen 23 hours ago",
		24 * time.Hour: "last seen 1 day ago", 47 * time.Hour: "last seen 1 day ago", 15 * 24 * time.Hour: "last seen 15 days ago",
		30 * time.Minute: "last seen less than an hour ago",
	} {
		if got := lastSeenText(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

func TestDurText(t *testing.T) {
	for s, want := range map[int]string{14 * 86400: "14 days", 86400: "1 day", 7200: "2 hours", 3600: "1 hour", 5400: "1h30m0s"} {
		if got := durText(s); got != want {
			t.Errorf("%d: %q, want %q", s, got, want)
		}
	}
}

func TestStatDiskReal(t *testing.T) {
	if runtime.GOOS != "linux" {
		if _, err := StatDisk(t.TempDir()); err == nil {
			t.Fatal("only Linux is supported")
		}
		return
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	d1, err := StatDisk(dir)
	if err != nil || d1.Total == 0 || d1.Free > d1.Total || d1.ID == "" {
		t.Fatalf("%+v %v", d1, err)
	}
	d2, err := StatDisk(sub)
	if err != nil || d2.ID != d1.ID {
		t.Fatalf("same filesystem, same ID: %q %q %v", d1.ID, d2.ID, err)
	}
	if !filepath.IsAbs(d1.ID) {
		t.Fatalf("the ID is the mount point: %q", d1.ID)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}
	if d3, err := StatDisk(link); err != nil || d3.ID != d1.ID {
		t.Fatalf("a symlink counts where it points: %q %v", d3.ID, err)
	}
	if _, err := StatDisk(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing path")
	}
}
