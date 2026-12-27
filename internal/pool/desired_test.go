package pool

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/peeraddr"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func settings(self string) Settings {
	return Settings{Self: self, SelfName: "me", PoolsDir: "/state/pools", FSWatcherDelayS: 10,
		PeerAddresses: map[string][]string{testDevice(3): {"tcp://10.0.0.3:22000"}}}
}

func memberState(members ...string) ledger.PoolState {
	s := ledger.PoolState{Exists: true, Open: true, Name: "p", Secret: []byte("s"), Ignores: []string{"(?d)node_modules"}, Members: map[string]ledger.Member{}}
	for i, m := range members {
		s.Members[m] = ledger.Member{Device: m, Name: string(rune('A' + i))}
	}
	return s
}

func TestParseJoinFolderID(t *testing.T) {
	if id, ok := ParseJoinFolderID("bk-abcdabcdabcdabcd-join"); !ok || id != "abcdabcdabcdabcd" {
		t.Fatalf("got %q %v", id, ok)
	}
	for _, bad := range []string{"bk-abc-ctl", "bk-abc", "other-join", "bk--join", "bk-a-b-join"} {
		if _, ok := ParseJoinFolderID(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDesireMemberPool(t *testing.T) {
	self, a, c := testDevice(1), testDevice(2), testDevice(3)
	v := PoolView{Local: store.Pool{ID: "pid", Name: "Projekte", Path: "/home/u/p", Status: store.StatusMember}, State: memberState(self, a, c)}
	d := Desire(settings(self), []PoolView{v}, nil)

	if len(d.Devices) != 3 || d.Devices[self].Name != "me" {
		t.Fatalf("devices = %+v", d.Devices)
	}
	if !slices.Equal(d.Devices[a].Addresses, []string{"dynamic"}) || !slices.Equal(d.Devices[c].Addresses, []string{"tcp://10.0.0.3:22000"}) {
		t.Fatalf("addresses: %+v", d.Devices)
	}
	data := d.Folders[DataFolderID("pid")]
	if data.Path != "/home/u/p" || data.Label != "Projekte" || data.Type != "sendreceive" || !data.FSWatcherEnabled || data.FSWatcherDelayS != 10 ||
		data.Versioning.Type != "staggered" || data.Versioning.Params["maxAge"] != "604800" || len(data.Devices) != 2 {
		t.Fatalf("data folder = %+v", data)
	}
	ctl := d.Folders[CtlFolderID("pid")]
	if ctl.Path != "/state/pools/pid" || ctl.FSWatcherDelayS != 1 || len(ctl.Devices) != 2 || ctl.Versioning.Type != "" {
		t.Fatalf("ctl folder = %+v", ctl)
	}
	off := 0
	v.Local.KeepVersionsS = &off
	if f := Desire(settings(self), []PoolView{v}, nil).Folders[DataFolderID("pid")]; f.Versioning.Type != "" {
		t.Fatalf("off: %+v", f.Versioning)
	}
	two := 2 * 24 * 3600
	v.Local.KeepVersionsS = &two
	if f := Desire(settings(self), []PoolView{v}, nil).Folders[DataFolderID("pid")]; f.Versioning.Params["maxAge"] != "172800" {
		t.Fatalf("2d: %+v", f.Versioning)
	}
	if !slices.Equal(d.Ignores[DataFolderID("pid")], []string{"(?d)node_modules"}) {
		t.Fatalf("ignores = %v", d.Ignores)
	}
	if _, ok := d.Folders[JoinFolderID("pid")]; ok {
		t.Fatal("member must not offer a join folder")
	}
}

func TestDesireUsesLedgerAddressesUnion(t *testing.T) {
	self, x := testDevice(1), testDevice(2)
	st1 := memberState(self, x)
	st1.Addresses = map[string][]string{x: {"tcp://x:1"}}
	st2 := memberState(self, x)
	st2.Addresses = map[string][]string{x: {"quic://x:1", "tcp://x:1"}}
	views := []PoolView{
		{Local: store.Pool{ID: "aaaaaaaaaaaaaaaa", Name: "a", Path: "/a", Status: store.StatusMember}, State: st1},
		{Local: store.Pool{ID: "bbbbbbbbbbbbbbbb", Name: "b", Path: "/b", Status: store.StatusMember}, State: st2},
	}
	d := Desire(settings(self), views, nil)
	want := []string{"quic://x:1", "tcp://x:1", "dynamic"}
	if got := d.Devices[x].Addresses; !slices.Equal(got, want) {
		t.Fatalf("addresses = %v, want %v", got, want)
	}
}

func TestDesireCapsUnitedLedgerAddressesPerDevice(t *testing.T) {
	self, x := testDevice(1), testDevice(2)
	var views []PoolView
	var all []string
	for p := range 3 {
		st := memberState(self, x)
		var addrs []string
		for i := range peeraddr.MaxAddresses {
			addrs = append(addrs, fmt.Sprintf("tcp://h%d%d:1", p, i))
		}
		all = append(all, addrs...)
		st.Addresses = map[string][]string{x: addrs}
		id := strings.Repeat(string(rune('a'+p)), 16)
		views = append(views, PoolView{Local: store.Pool{ID: id, Name: id, Path: "/" + id, Status: store.StatusMember}, State: st})
	}
	d := Desire(settings(self), views, nil)
	slices.Sort(all)
	want := append(all[:peeraddr.MaxAddresses:peeraddr.MaxAddresses], "dynamic")
	if got := d.Devices[x].Addresses; !slices.Equal(got, want) {
		t.Fatalf("addresses = %v, want %v", got, want)
	}
}

func TestDesirePeerAddressesOverrideLedger(t *testing.T) {
	self, x := testDevice(1), testDevice(2)
	st := memberState(self, x)
	st.Addresses = map[string][]string{x: {"tcp://x:1"}}
	s := settings(self)
	s.PeerAddresses = map[string][]string{x: {"tcp://127.0.0.1:5"}}
	d := Desire(s, []PoolView{{Local: store.Pool{ID: "aaaaaaaaaaaaaaaa", Name: "a", Path: "/a", Status: store.StatusMember}, State: st}}, nil)
	if got := d.Devices[x].Addresses; !slices.Equal(got, []string{"tcp://127.0.0.1:5"}) {
		t.Fatalf("addresses = %v", got)
	}
}

func TestDesireIgnoresAddressesOfNonMembers(t *testing.T) {
	self, x := testDevice(1), testDevice(2)
	st := memberState(self)
	st.Addresses = map[string][]string{x: {"tcp://x:1"}} // x not a member
	views := []PoolView{{Local: store.Pool{ID: "aaaaaaaaaaaaaaaa", Name: "a", Path: "/a", Status: store.StatusMember}, State: st}}
	d := Desire(settings(self), views, map[string]string{x: "cand"})
	if got := d.Devices[x].Addresses; !slices.Equal(got, []string{"dynamic"}) {
		t.Fatalf("addresses = %v", got)
	}
}

func TestDesireJoiningPool(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	secret := make([]byte, 32)
	code := invite.Code{PoolID: "pid", Secret: secret, Name: "p", Devices: []string{a}}
	v := PoolView{Local: store.Pool{ID: "pid", Status: store.StatusJoining}, Invite: code}
	d := Desire(settings(self), []PoolView{v}, nil)
	join := d.Folders[JoinFolderID("pid")]
	if join.Label != invite.JoinLabel(invite.Proof(secret, "pid", self)) || join.Path != "/state/pools/pid-join" || join.Devices[0].DeviceID != a {
		t.Fatalf("join folder = %+v", join)
	}
	if _, ok := d.Folders[DataFolderID("pid")]; ok {
		t.Fatal("joining device must not have the data folder yet")
	}
	if _, ok := d.Folders[CtlFolderID("pid")]; !ok || len(d.Devices) != 2 {
		t.Fatalf("folders=%v devices=%v", d.Folders, d.Devices)
	}
}

func TestDesireOffersRemovalNotice(t *testing.T) {
	self, a, gone, old := testDevice(1), testDevice(2), testDevice(8), testDevice(9)
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	st := memberState(self, a)
	st.Removed = map[string]time.Time{gone: now.Add(-time.Hour), old: now.Add(-8 * 24 * time.Hour)}
	st.RemovedLamport = map[string]uint64{gone: 12, old: 3}
	s := settings(self)
	s.Now, s.RemovalNotice = now, 7*24*time.Hour
	d := Desire(s, []PoolView{{Local: store.Pool{ID: "pid", Path: "/p", Status: store.StatusMember}, State: st}}, nil)
	f, ok := d.Folders[RemovedFolderID("pid")]
	if !ok || len(f.Devices) != 1 || f.Devices[0].DeviceID != gone {
		t.Fatalf("removal notice folder = %+v", f)
	}
	if l, ok := invite.RemovalLamport(f.Label, gone); !ok || l != st.RemovedLamport[gone] || l == 0 {
		t.Fatalf("notice label %q does not carry the removal lamport %d", f.Label, st.RemovedLamport[gone])
	}
	for _, fid := range []string{DataFolderID("pid"), CtlFolderID("pid")} {
		if sharedWithDev(d.Folders[fid], gone) {
			t.Fatalf("removed device still gets %s", fid)
		}
	}
	if _, ok := d.Devices[old]; ok {
		t.Fatal("notice period over: device must be dropped")
	}
}

func sharedWithDev(f syncthing.Folder, dev string) bool {
	for _, d := range f.Devices {
		if d.DeviceID == dev {
			return true
		}
	}
	return false
}

func TestDesireLeavingRemovedPausedCandidates(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	leaving := PoolView{Local: store.Pool{ID: "l", Status: store.StatusLeaving}, State: memberState(a)}
	removed := PoolView{Local: store.Pool{ID: "r", Status: store.StatusRemoved}, State: memberState(a)}
	paused := PoolView{Local: store.Pool{ID: "x", Path: "/p", Status: store.StatusMember}, State: memberState(self), Paused: true}
	cand := testDevice(9)
	d := Desire(settings(self), []PoolView{leaving, removed, paused}, map[string]string{cand: "newbie"})
	if _, ok := d.Folders[CtlFolderID("l")]; !ok {
		t.Fatal("leaving pool keeps ctl folder")
	}
	if _, ok := d.Folders[DataFolderID("l")]; ok {
		t.Fatal("leaving pool must drop data folder")
	}
	for id := range d.Folders {
		if id == DataFolderID("r") || id == CtlFolderID("r") {
			t.Fatalf("removed pool has folder %s", id)
		}
	}
	if !d.Folders[DataFolderID("x")].Paused {
		t.Fatal("paused view must pause data folder")
	}
	if d.Devices[cand].Name != "newbie" {
		t.Fatalf("candidate device = %+v", d.Devices[cand])
	}
}

func TestValidPoolID(t *testing.T) {
	id, err := invite.NewPoolID()
	if err != nil || !validPoolID(id) {
		t.Fatalf("NewPoolID %q not valid: %v", id, err)
	}
	for _, bad := range []string{"", "../evil", "abcdabcdabcdabc", "abcdabcdabcdabcda", "ABCDABCDABCDABCD", "abcdabcdabcdabc1", "abcdabcd/bcdabcd"} {
		if validPoolID(bad) {
			t.Errorf("validPoolID(%q) = true", bad)
		}
	}
}

// Review minor 5: the removal notice carries no data and must not become a
// live bidirectional folder between two devices that removed each other.
func TestDesireRemovalNoticeIsSendOnly(t *testing.T) {
	self, gone := testDevice(1), testDevice(8)
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	st := memberState(self)
	st.Removed = map[string]time.Time{gone: now}
	st.RemovedLamport = map[string]uint64{gone: 5}
	s := settings(self)
	s.Now, s.RemovalNotice = now, time.Hour
	d := Desire(s, []PoolView{{Local: store.Pool{ID: "pid", Path: "/p", Status: store.StatusMember}, State: st}}, nil)
	if f := d.Folders[RemovedFolderID("pid")]; f.Type != "sendonly" {
		t.Fatalf("removal notice type = %q, want sendonly", f.Type)
	}
}

// Review minor 7 and finding 2: data folders keep every conflict copy, control
// folders never accept deletions from other devices.
func TestDesireConflictAndDeletePolicy(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	member := PoolView{Local: store.Pool{ID: "pid", Path: "/p", Status: store.StatusMember}, State: memberState(self, a)}
	leaving := PoolView{Local: store.Pool{ID: "lid", Status: store.StatusLeaving}, State: memberState(self, a)}
	joining := PoolView{Local: store.Pool{ID: "jid", Status: store.StatusJoining}, Invite: invite.Code{PoolID: "jid", Secret: []byte("s"), Devices: []string{a}}}
	d := Desire(settings(self), []PoolView{member, leaving, joining}, nil)
	if f := d.Folders[DataFolderID("pid")]; f.MaxConflicts != -1 || f.IgnoreDelete {
		t.Fatalf("data folder maxConflicts=%d ignoreDelete=%v, want -1/false", f.MaxConflicts, f.IgnoreDelete)
	}
	for _, id := range []string{CtlFolderID("pid"), CtlFolderID("lid"), CtlFolderID("jid")} {
		if f := d.Folders[id]; !f.IgnoreDelete || f.MaxConflicts != passiveMaxConflicts {
			t.Fatalf("%s: ignoreDelete=%v maxConflicts=%d", id, f.IgnoreDelete, f.MaxConflicts)
		}
	}
	if f := d.Folders[JoinFolderID("jid")]; f.MaxConflicts != passiveMaxConflicts {
		t.Fatalf("join folder maxConflicts = %d", f.MaxConflicts)
	}
}

// Review finding 1: a removal known only from a notice is provisional: the
// control folder stays (so the ledger can show the removal lost), the data
// folder goes. A confirmed removal keeps nothing.
func TestDesireProvisionallyRemovedKeepsControlFolder(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	prov := PoolView{Local: store.Pool{ID: "pid", Path: "/p", Status: store.StatusRemoved, RemovedNotice: 7}, State: memberState(self, a)}
	d := Desire(settings(self), []PoolView{prov}, nil)
	if f, ok := d.Folders[CtlFolderID("pid")]; !ok || !sharedWithDev(f, a) || !f.IgnoreDelete {
		t.Fatalf("ctl folder = %+v", f)
	}
	if _, ok := d.Folders[DataFolderID("pid")]; ok {
		t.Fatal("provisionally removed device keeps syncing data")
	}
	if _, ok := d.Devices[a]; !ok {
		t.Fatal("member device dropped")
	}
}

// Changing a pool's keep-versions makes the reconciler update the data
// folder (and only it) in Syncthing.
func TestKeepVersionsChangeUpdatesDataFolder(t *testing.T) {
	self, a := testDevice(1), testDevice(2)
	v := PoolView{Local: store.Pool{ID: "pid", Name: "p", Path: "/home/u/p", Status: store.StatusMember}, State: memberState(self, a)}
	have := Desire(settings(self), []PoolView{v}, nil)
	var haveFolders []syncthing.Folder
	for _, f := range have.Folders {
		haveFolders = append(haveFolders, f)
	}
	if p := Diff(have, nil, haveFolders, nil); len(p.PutFolders) != 0 {
		t.Fatalf("unchanged settings must not touch folders: %+v", p.PutFolders)
	}
	for _, keep := range []int{2 * 24 * 3600, 0} {
		k := keep
		v.Local.KeepVersionsS = &k
		p := Diff(Desire(settings(self), []PoolView{v}, nil), nil, haveFolders, nil)
		if len(p.PutFolders) != 1 || p.PutFolders[0].ID != DataFolderID("pid") {
			t.Fatalf("keep=%d: PutFolders = %+v", keep, p.PutFolders)
		}
	}
}
