package daemon

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// The systemd unit must give the daemon its whole shutdown budget: API,
// waiting for borg's checkpoint after SIGINT, then Syncthing's own stop
// (10 s grace in the supervisor). Otherwise systemd SIGKILLs borg mid
// checkpoint and Syncthing with it (final review I4).
func TestUnitStopTimeoutCoversTheShutdownBudget(t *testing.T) {
	b, err := os.ReadFile("../../packaging/systemd/blackup.service.in")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^TimeoutStopSec=(\d+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no TimeoutStopSec=<seconds> in the unit")
	}
	n, _ := strconv.Atoi(string(m[1]))
	const margin = 30 * time.Second
	if need := apiShutdownTimeout + borgStopTimeout + syncthing.StopGrace + margin; time.Duration(n)*time.Second < need {
		t.Fatalf("TimeoutStopSec=%d, need at least %v", n, need)
	}
}
