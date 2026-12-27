//go:build integration

package integration

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/testnet"
)

// Helpers for the hub scenarios (spec phase 2 §7.2, H1-H9). The hub is an
// ordinary member that happens to be always on; nothing here is special to
// it except the test topology.

// Whether hubPool cuts the direct link between the clients A and B.
const (
	cutAB    = true
	keepAB   = false
	hubIndex = 2
)

// hubPool builds clients A (node 0) and B (node 1) and hub H (node 2), all
// members of pool "proj": A created it, H joined A, then B joined with an
// invite code from A. With cut (cutAB) the A<->B link is cut before anything
// starts and stays cut for the whole test, so A and B only ever meet through
// H; with keepAB all links are open. edit is applied to every node's config
// before the daemons start.
func hubPool(t *testing.T, cut bool, edit ...func(*config.Config)) (c *Cluster, dirA, dirB, dirH string) {
	t.Helper()
	c = NewCluster(t, 3)
	for _, n := range c.Nodes {
		for _, e := range edit {
			n.EditConfig(e)
		}
	}
	if cut {
		c.Link(0, 1).Cut()
	}
	c.StartAll()
	A, B, H := c.Node(0), c.Node(1), c.Node(hubIndex)
	var code string
	dirA, code = c.CreatePool(A, "proj")
	dirH = c.Join(H, code, "proj")
	WaitMembers(t, []*Node{A, H}, "proj", 2, 90*time.Second)
	dirB = c.Join(B, inviteCode(t, A, "proj"), "proj")
	WaitMembers(t, c.Nodes, "proj", 3, 120*time.Second)
	return c, dirA, dirB, dirH
}

// hubMember is n's view of member hubID in pool.
func hubMember(t *testing.T, n *Node, pool, hubID string) model.MemberView {
	t.Helper()
	for _, m := range n.Pool(pool).MemberList {
		if m.Device == hubID {
			return m
		}
	}
	t.Fatalf("%s: %s not a member of %s", n.Name, hubID[:7], pool)
	return model.MemberView{}
}

// waitLedgerAddr waits until n's ledger view of pool "proj" lists exactly
// want as the announced addresses of member hubID.
func waitLedgerAddr(t *testing.T, n *Node, hubID string, want []string) {
	t.Helper()
	Eventually(t, 90*time.Second, n.Name+" sees the announced addresses of "+hubID[:7], func() (bool, string) {
		got := hubMember(t, n, "proj", hubID).Addresses
		return slices.Equal(got, want), fmt.Sprint(got)
	})
}

// hubAddrs returns the addresses n's Syncthing has configured for device
// hubID (nil if the device is not configured).
func hubAddrs(t *testing.T, n *Node, hubID string) []string {
	t.Helper()
	devs, err := syncthingAPI(t, n).Devices(context.Background())
	if err != nil {
		t.Fatalf("%s: syncthing devices: %v", n.Name, err)
	}
	for _, d := range devs {
		if d.DeviceID == hubID {
			return d.Addresses
		}
	}
	return nil
}

// waitHubAddrs waits until n's Syncthing has exactly want configured as the
// addresses of hubID.
func waitHubAddrs(t *testing.T, n *Node, hubID string, want []string) {
	t.Helper()
	Eventually(t, 90*time.Second, n.Name+"'s syncthing addresses for "+hubID[:7], func() (bool, string) {
		got := hubAddrs(t, n, hubID)
		return slices.Equal(got, want), fmt.Sprint(got)
	})
}

// assertNeverConnected checks, in both directions, that the Syncthings of a
// and b are not connected now and never were: Syncthing persists a device's
// last-seen time in its database (across restarts), and it stays at the
// epoch until the first connection. This is the real check that the clients
// only met through the hub; counting bytes on the cut proxies could not fail.
func assertNeverConnected(t *testing.T, a, b *Node) {
	t.Helper()
	for _, p := range [][2]*Node{{a, b}, {b, a}} {
		n, peer := p[0], p[1]
		api := syncthingAPI(t, n)
		conns, err := api.Connections(context.Background())
		if err != nil {
			t.Fatalf("%s: syncthing connections: %v", n.Name, err)
		}
		if conns[peer.ID].Connected {
			t.Errorf("%s is connected to %s (%s)", n.Name, peer.Name, conns[peer.ID].Address)
		}
		stats, err := api.DeviceStats(context.Background())
		if err != nil {
			t.Fatalf("%s: syncthing device stats: %v", n.Name, err)
		}
		if seen := stats[peer.ID].LastSeen; !seen.IsZero() && seen.Unix() > 0 {
			t.Errorf("%s has seen %s at %v: they were connected directly", n.Name, peer.Name, seen)
		}
	}
}

// extraProxy is an additional proxy to node n, for addresses a test hands
// out itself (e.g. an announced hub address). It is closed at test end.
func extraProxy(t *testing.T, n *Node) *testnet.Proxy {
	t.Helper()
	p := newProxy(t, n.Port)
	t.Cleanup(func() { p.Close() })
	return p
}
