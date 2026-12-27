//go:build integration

package integration

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// H6a: B leaves while A is offline; A learns it from the hub.
func TestHubCarriesLeave(t *testing.T) {
	c, _, _, _ := hubPool(t, cutAB)
	A, B, H := c.Node(0), c.Node(1), c.Node(hubIndex)
	c.Link(0, 2).Cut() // A offline
	B.MustCLIRetry(60*time.Second, "pool", "leave", "proj")
	WaitMembers(t, []*Node{H}, "proj", 2, 90*time.Second)
	Eventually(t, 120*time.Second, "B finished leaving", func() (bool, string) {
		names := poolNames(t, B)
		return !slices.Contains(names, "proj"), fmt.Sprint(names)
	})
	if d := A.Pool("proj"); d.Members != 3 {
		t.Fatalf("A learned about the leave while offline: %d members", d.Members)
	}
	c.Link(0, 2).Restore()
	WaitMembers(t, []*Node{A}, "proj", 2, 120*time.Second)
	if got := A.MemberIDs("proj"); !slices.Equal(got, sortedIDs(A.ID, H.ID)) {
		t.Fatalf("A's members: %v", got)
	}
	assertNeverConnected(t, A, B)
}

// H6b: the hub removes B while A is offline; B gets the removal notice, A
// learns it from the hub.
func TestHubCarriesRemoval(t *testing.T) {
	c, _, _, _ := hubPool(t, cutAB)
	A, B, H := c.Node(0), c.Node(1), c.Node(hubIndex)
	c.Link(0, 2).Cut() // A offline
	H.MustCLIRetry(60*time.Second, "pool", "remove", "proj", "node-"+B.Name)
	waitStatus(t, B, "proj", "removed", 120*time.Second)
	if d := A.Pool("proj"); d.Members != 3 {
		t.Fatalf("A learned about the removal while offline: %d members", d.Members)
	}
	c.Link(0, 2).Restore()
	WaitMembers(t, []*Node{A}, "proj", 2, 120*time.Second)
	if got := A.MemberIDs("proj"); !slices.Equal(got, sortedIDs(A.ID, H.ID)) {
		t.Fatalf("A's members: %v", got)
	}
	assertNeverConnected(t, A, B)
}

// H7: removing the hub leaves the clients syncing; its announced address
// disappears from their Syncthing configuration.
func TestRemoveHub(t *testing.T) {
	c, dirA, dirB, dirH := hubPool(t, keepAB)
	A, B, H := c.Node(0), c.Node(1), c.Node(hubIndex)
	direct := fmt.Sprintf("tcp://127.0.0.1:%d", H.Port)
	H.MustCLIRetry(60*time.Second, "device", "addresses", "set", direct)
	waitLedgerAddr(t, A, H.ID, []string{direct})
	// Without a static address A's Syncthing only has the ledger's one.
	A.Stop()
	A.EditConfig(func(cfg *config.Config) { delete(cfg.PeerAddresses, H.ID) })
	A.Start()
	waitHubAddrs(t, A, H.ID, []string{direct, "dynamic"})

	A.MustCLIRetry(60*time.Second, "pool", "remove", "proj", "node-"+H.Name)
	WaitMembers(t, []*Node{A, B}, "proj", 2, 90*time.Second)
	waitStatus(t, H, "proj", "removed", 120*time.Second)
	for _, n := range []*Node{A, B} {
		Eventually(t, 60*time.Second, "hub address gone from "+n.Name+"'s syncthing", func() (bool, string) {
			got := hubAddrs(t, n, H.ID)
			return !slices.Contains(got, direct), fmt.Sprint(got)
		})
	}
	WriteFile(t, filepath.Join(dirA, "after.txt"), "x")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB)
	consistently(t, 10*time.Second, "the removed hub gets no new files", func() (bool, string) {
		return absent(t, "after.txt", dirH)
	})
}

// H8: A sees how far the hub is, also while the hub is disconnected.
func TestHubSyncStatus(t *testing.T) {
	c, dirA, dirB, dirH := hubPool(t, keepAB)
	A, H := c.Node(0), c.Node(hubIndex)
	WriteFile(t, filepath.Join(dirA, "s1.txt"), "1")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB, dirH)
	Eventually(t, 60*time.Second, "hub up to date", func() (bool, string) {
		m := hubMember(t, A, "proj", H.ID)
		return m.Completion != nil && *m.Completion >= 100 && m.NeedFiles == 0, fmt.Sprintf("%+v", m)
	})
	c.Isolate(hubIndex) // H must not catch up through B either
	Eventually(t, 60*time.Second, "hub shown offline with its old completion", func() (bool, string) {
		m := hubMember(t, A, "proj", H.ID)
		return !m.Online && m.LastSeen != nil && m.Completion != nil && *m.Completion >= 100, fmt.Sprintf("%+v", m)
	})
	for i := range 3 {
		WriteFile(t, filepath.Join(dirA, fmt.Sprintf("n%d.txt", i)), "x")
	}
	scanNow(t, A, "proj")
	Eventually(t, 60*time.Second, "hub shown behind", func() (bool, string) {
		m := hubMember(t, A, "proj", H.ID)
		return m.Completion != nil && *m.Completion < 100 && m.NeedFiles >= 3, fmt.Sprintf("%+v", m)
	})
	assertMembersSynced(t, A, "proj", H.ID)
	c.Heal(hubIndex)
	Eventually(t, 120*time.Second, "hub caught up", func() (bool, string) {
		m := hubMember(t, A, "proj", H.ID)
		return m.Completion != nil && *m.Completion >= 100 && m.NeedFiles == 0, fmt.Sprintf("%+v", m)
	})
}

// assertMembersSynced checks that n's pool summary counts exactly the other
// members that pool show reports at completion 100, and that behind (a
// member known to be behind) is not one of them. pool list and pool show
// are two queries, so it retries until both agree.
func assertMembersSynced(t *testing.T, n *Node, pool, behind string) {
	t.Helper()
	Eventually(t, 30*time.Second, "members_synced matches pool show", func() (bool, string) {
		var synced []string
		for _, m := range n.Pool(pool).MemberList {
			if !m.Self && m.Completion != nil && *m.Completion >= 100 {
				synced = append(synced, m.Device)
			}
		}
		if slices.Contains(synced, behind) {
			return false, fmt.Sprintf("%s counted as synced: %v", behind[:7], synced)
		}
		var pools []model.PoolSummary
		n.JSON(&pools, "pool", "list")
		for _, p := range pools {
			if p.Name == pool {
				return p.OtherMembers == 2 && p.MembersSynced == len(synced),
					fmt.Sprintf("summary %+v, synced per pool show %v", p, synced)
			}
		}
		return false, fmt.Sprintf("%s not in %+v", pool, pools)
	})
}

// H9: history, pending files, traffic statistics and pool events.
func TestHubHistoryPendingStatsEvents(t *testing.T) {
	// A<->B stays cut for the whole test: A's and B's changes reach each other
	// only through the hub, which is what H9 looks at.
	c, dirA, dirB, dirH := hubPool(t, cutAB, func(cfg *config.Config) { cfg.StatsIntervalS = 1 })
	A, B, H := c.Node(0), c.Node(1), c.Node(hubIndex)
	WriteFile(t, filepath.Join(dirA, "h9.txt"), "x")
	WaitConverged(t, 120*time.Second, nil, dirA, dirB, dirH)
	hasEntry := func(n *Node, origin, device string) func() (bool, string) {
		return func() (bool, string) {
			var es []model.HistoryEntry
			n.JSON(&es, "pool", "history", "proj", "--limit", "0")
			for _, e := range es {
				if e.Path == "h9.txt" && e.Origin == origin && e.Device == device {
					return true, ""
				}
			}
			return false, fmt.Sprintf("%+v", es)
		}
	}
	Eventually(t, 60*time.Second, "local entry on A", hasEntry(A, "local", A.ID))
	Eventually(t, 60*time.Second, "remote entry on H", hasEntry(H, "remote", A.ID))
	Eventually(t, 60*time.Second, "remote entry on B", hasEntry(B, "remote", A.ID))

	c.Link(0, 2).Cut() // B only reaches H, so nothing gets to H now
	Eventually(t, 60*time.Second, "hub offline", func() (bool, string) {
		m := hubMember(t, A, "proj", H.ID)
		return !m.Online, fmt.Sprintf("%+v", m)
	})
	want := []string{"p1.txt", "p2.txt", "p3.txt"}
	for _, f := range want {
		WriteFile(t, filepath.Join(dirA, f), f)
	}
	scanNow(t, A, "proj")
	Eventually(t, 60*time.Second, "exactly the new files pending for the hub", func() (bool, string) {
		var v model.PendingView
		A.JSON(&v, "pool", "pending", "proj", "--device", "node-"+H.Name, "--all")
		var got []string
		for _, f := range v.Files {
			got = append(got, f.Path)
		}
		slices.Sort(got)
		return slices.Equal(got, want) && v.TotalItems == len(want), fmt.Sprintf("%+v", v)
	})

	Eventually(t, 60*time.Second, "traffic with the hub counted", func() (bool, string) {
		var sv model.StatsView
		A.JSON(&sv, "stats")
		for _, d := range sv.Devices {
			if d.Device == H.ID {
				return d.Total.In > 0 && d.Total.Out > 0, fmt.Sprintf("%+v", d)
			}
		}
		return false, fmt.Sprintf("%+v", sv)
	})

	eventsJSON := A.MustCLI("pool", "events", "proj", "--limit", "0", "--json")
	var evs []model.PoolEvent
	if err := json.Unmarshal([]byte(eventsJSON), &evs); err != nil {
		t.Fatalf("decode %q: %v", eventsJSON, err)
	}
	// Device is the member that admitted the newcomer; Text names the newcomer.
	var joined []string
	for _, e := range evs {
		if e.Type == "joined" && e.Applied {
			joined = append(joined, e.Text)
		}
	}
	slices.Sort(joined)
	wantJoined := []string{
		fmt.Sprintf("joined node-%s (%s)", B.Name, B.ID[:7]),
		fmt.Sprintf("joined node-%s (%s)", H.Name, H.ID[:7]),
	}
	if !slices.Equal(joined, wantJoined) {
		t.Fatalf("joined events %q, want %q: %+v", joined, wantJoined, evs)
	}
	code := inviteCode(t, A, "proj")
	outputs := map[string]string{
		"pool events --json": eventsJSON,
		"pool events":        A.MustCLI("pool", "events", "proj", "--limit", "0"),
		"pool history":       A.MustCLI("pool", "history", "proj", "--limit", "0", "--json"),
	}
	assertNoSecret(t, code, outputs)
	assertNeverConnected(t, A, B)
}

// assertNoSecret checks that none of outputs contains the pool secret from
// invite code (raw or in any usual text encoding) or the code itself.
func assertNoSecret(t *testing.T, code string, outputs map[string]string) {
	t.Helper()
	ic, err := invite.Decode(code)
	if err != nil {
		t.Fatal(err)
	}
	s := ic.Secret
	forms := []string{code, string(s), hex.EncodeToString(s), strings.ToUpper(hex.EncodeToString(s)),
		base64.StdEncoding.EncodeToString(s), base64.RawStdEncoding.EncodeToString(s),
		base64.URLEncoding.EncodeToString(s), base64.RawURLEncoding.EncodeToString(s)}
	for what, out := range outputs {
		for _, f := range forms {
			if strings.Contains(out, f) {
				t.Errorf("%s output contains the pool secret", what)
			}
		}
	}
}
