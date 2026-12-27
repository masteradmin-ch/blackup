//go:build integration

package integration

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
)

// rejoinBan is the join_ban_s for TestRejoinRightAfterLeave: far longer than
// the whole scenario may take, so a ban on the re-joining device shows up as
// a timeout instead of passing unnoticed (the harness default is 5 s).
const rejoinBan = 600 * time.Second

// rejoinRejectAfter is its join_reject_after_s. The harness' 20 s equals the
// cooldown here (min(probe 20 s, ban)), so a re-join landing right in A's
// cooldown could turn "rejected" just before A takes it on; 60 s leaves
// room for cooldown plus reconnect and reconcile ticks.
const rejoinRejectAfter = 60 * time.Second

// setJoinTimes rewrites join_ban_s and join_reject_after_s in every node's
// config; call before StartAll.
func setJoinTimes(t *testing.T, c *Cluster, ban, rejectAfter time.Duration) {
	t.Helper()
	for _, n := range c.Nodes {
		path := filepath.Join(n.Home, configFileName)
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg.JoinBanS = int(ban / time.Second)
		cfg.JoinRejectAfterS = int(rejectAfter / time.Second)
		if err := cfg.Save(path); err != nil {
			t.Fatal(err)
		}
	}
}

// waitFor polls cond until it holds or timeout passes and reports whether
// it held; unlike Eventually it does not fail the test.
func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(pollInterval)
	}
	return true
}

// E2E finding B1: right after `leave` the members see the former member as
// an unknown device without a join offer and drop it after the probe
// timeout. That drop must not ban it: a fresh `join` gets in well within
// join_ban_s.
func TestRejoinRightAfterLeave(t *testing.T) {
	c := NewCluster(t, 2)
	setJoinTimes(t, c, rejoinBan, rejoinRejectAfter)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	_, code := c.CreatePool(A, "proj")
	c.Join(B, code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 120*time.Second)

	B.MustCLIRetry(60*time.Second, "pool", "leave", "proj")
	WaitMembers(t, []*Node{A}, "proj", 1, 60*time.Second)
	Eventually(t, 60*time.Second, "B forgets the pool", func() (bool, string) {
		names := poolNames(t, B)
		return len(names) == 0, fmt.Sprint("pools: ", names)
	})
	// Usually the former member shows up on A as an unknown device and is
	// dropped after the probe timeout (20 s); before the fix this banned it
	// (logged then as "rejected device without valid invite"). Whether the
	// leave races like that depends on timing, so a missing drop is only
	// logged: the essential check is the re-join below.
	if waitFor(90*time.Second, func() bool {
		return logHasLine(t, A, "dropped unknown device", B.ID) || logHasLine(t, A, "rejected device", B.ID)
	}) {
		t.Log("A dropped the former member as an unknown device before the re-join")
	} else {
		t.Log("A never listed the former member as an unknown device; re-joining anyway")
	}
	if logHasLine(t, A, "invalid join proof", B.ID) {
		t.Fatal("A banned the former member although it offered no join")
	}

	var res struct {
		Code string `json:"code"`
	}
	A.JSON(&res, "pool", "invite", "proj")
	start := time.Now()
	c.Join(B, res.Code, "proj")
	// 120 s: probe timeout + cooldown (20 s each here) plus slack, far
	// below rejoinBan. B must stay "joining" until it is a member.
	Eventually(t, 120*time.Second, "B member again", func() (bool, string) {
		d, err := B.TryPool("proj")
		if err != nil {
			return false, err.Error()
		}
		if d.Status == "rejected" {
			t.Fatalf("B shows rejected during the re-join after %v: %s", time.Since(start), d.Error)
		}
		return d.Status == "member", "status=" + d.Status
	})
	WaitMembers(t, c.Nodes, "proj", 2, 60*time.Second)
	t.Logf("re-join after leave took %v (join_ban_s %v)", time.Since(start), rejoinBan)

	WriteFile(t, filepath.Join(A.Dir("proj"), "after-rejoin.txt"), "r")
	WaitConverged(t, 60*time.Second, nil, A.Dir("proj"), B.Dir("proj"))
	if got := ReadFile(t, filepath.Join(B.Dir("proj"), "after-rejoin.txt")); got != "r" {
		t.Fatalf("B after re-join: after-rejoin.txt = %q", got)
	}
}
