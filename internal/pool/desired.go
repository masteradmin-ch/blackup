package pool

import (
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/peeraddr"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// PoolView is everything the reconciler needs to know about one local pool.
type PoolView struct {
	Local  store.Pool
	State  ledger.PoolState
	Invite invite.Code // decoded Local.Invite while joining/rejected
	Paused bool        // path conflict detected at runtime
}

// Settings are the machine wide inputs of Desire.
type Settings struct {
	Self            string
	SelfName        string
	PoolsDir        string
	PeerAddresses   map[string][]string
	FSWatcherDelayS int
	Now             time.Time
	RemovalNotice   time.Duration // how long removed devices are told about their removal
	IgnoreBackupDir string        // see Desired.IgnoreBackupDir
}

// Desired is the complete Syncthing configuration blackup wants.
type Desired struct {
	Self    string // the local device: never deleted, addresses left to Syncthing
	Devices map[string]syncthing.Device
	Folders map[string]syncthing.Folder
	Ignores map[string][]string // data folder ID -> ignore lines
	// Hold lists folder IDs to leave exactly as Syncthing has them (e.g. the
	// folders of a pool whose ledger cannot be read right now): never put,
	// deleted or re-ignored, and the devices they are shared with are kept.
	Hold map[string]bool
	// PoolNames maps pool ID -> local name, only for logging.
	PoolNames map[string]string
	// IgnoreBackupDir receives a pool folder's own differing .stignore
	// before blackup writes its ignore file ("" = no backups).
	IgnoreBackupDir string
}

// DefaultKeepVersionsS is how long replaced file versions are kept unless
// the pool says otherwise (7 days, Phase-3 spec §7a.1).
const DefaultKeepVersionsS = 7 * 24 * 3600

// KeepVersions is the pool's version retention in seconds (0 = none).
func KeepVersions(p store.Pool) int {
	if p.KeepVersionsS == nil {
		return DefaultKeepVersionsS
	}
	return *p.KeepVersionsS
}

func dataVersioning(p store.Pool) syncthing.Versioning {
	keep := KeepVersions(p)
	if keep == 0 {
		return passiveVersioning()
	}
	return syncthing.Versioning{
		Type: "staggered", Params: map[string]string{"maxAge": strconv.Itoa(keep)},
		CleanupIntervalS: 3600, FSType: "basic",
	}
}

// passiveWatcherDelayS is the value Syncthing itself defaults fsWatcherDelayS
// to when it is left at zero (see stfake.Fake.PutFolder). Folders that don't
// care about the watcher delay (fsWatcherEnabled is false) still set it
// explicitly to this value, so that a diff against what Syncthing reports
// back never sees the zero value we didn't ask for and re-applies forever.
const passiveWatcherDelayS = 10

// passiveVersioning is the zero-configuration Versioning normalized the same
// way Syncthing normalizes it (non-nil params, fsType "basic"), used for
// folders that don't version at all (ctl, join, removal-notice).
func passiveVersioning() syncthing.Versioning {
	return syncthing.Versioning{Params: map[string]string{}, FSType: "basic"}
}

// Desire computes the wanted Syncthing configuration. It is a pure function.
// passiveMaxConflicts is Syncthing's own default, set explicitly for the
// folders that should never see conflicts (ctl, join, removal-notice), so
// that a diff never sees the zero value we didn't ask for.
const passiveMaxConflicts = 10

func Desire(s Settings, views []PoolView, candidates map[string]string) Desired {
	d := Desired{
		Self:      s.Self,
		Devices:   map[string]syncthing.Device{s.Self: {DeviceID: s.Self, Name: s.SelfName, Addresses: []string{"dynamic"}}},
		Folders:   map[string]syncthing.Folder{},
		Ignores:   map[string][]string{},
		PoolNames: map[string]string{}, IgnoreBackupDir: s.IgnoreBackupDir,
	}
	fromLedger := ledgerAddresses(views)
	addPeer := func(id, name string) {
		if id == s.Self {
			return
		}
		dev, ok := d.Devices[id]
		if !ok {
			dev = syncthing.Device{DeviceID: id, Addresses: s.addresses(id, fromLedger)}
		}
		if dev.Name == "" {
			dev.Name = name
		}
		d.Devices[id] = dev
	}
	for _, v := range views {
		id := v.Local.ID
		d.PoolNames[id] = v.Local.Name
		switch v.Local.Status {
		case store.StatusMember:
			peers := memberPeers(v.State, s.Self)
			for _, m := range v.State.SortedMembers() {
				addPeer(m.Device, m.Name)
			}
			d.Folders[CtlFolderID(id)] = ctlFolder(s, id, peers)
			d.Folders[DataFolderID(id)] = dataFolder(s, v, peers)
			d.Ignores[DataFolderID(id)] = append([]string{}, v.State.Ignores...)
			var notify []string
			lamports := map[string]uint64{}
			for _, dev := range slices.Sorted(maps.Keys(v.State.Removed)) {
				if dev != s.Self && s.Now.Sub(v.State.Removed[dev]) < s.RemovalNotice {
					notify = append(notify, dev)
					lamports[dev] = v.State.RemovedLamport[dev]
					addPeer(dev, "")
				}
			}
			if len(notify) > 0 {
				d.Folders[RemovedFolderID(id)] = syncthing.Folder{
					ID: RemovedFolderID(id), Label: invite.RemovedLabel(lamports), Path: RemovedDir(s.PoolsDir, id),
					Type: "sendonly", Devices: folderDevices(notify), FSWatcherEnabled: false,
					FSWatcherDelayS: passiveWatcherDelayS, RescanIntervalS: 3600, Versioning: passiveVersioning(),
					MaxConflicts: passiveMaxConflicts,
				}
			}
		case store.StatusJoining, store.StatusRejected:
			peers := sortedWithout(v.Invite.Devices, s.Self)
			for _, p := range peers {
				addPeer(p, "")
			}
			d.Folders[CtlFolderID(id)] = ctlFolder(s, id, peers)
			d.Folders[JoinFolderID(id)] = syncthing.Folder{
				ID: JoinFolderID(id), Label: invite.JoinLabel(invite.Proof(v.Invite.Secret, id, s.Self)),
				Path: JoinDir(s.PoolsDir, id), Type: "sendreceive", Devices: folderDevices(peers),
				FSWatcherEnabled: false, FSWatcherDelayS: passiveWatcherDelayS, RescanIntervalS: 3600,
				Versioning: passiveVersioning(), MaxConflicts: passiveMaxConflicts,
			}
		case store.StatusRemoved:
			if v.Local.RemovedNotice == 0 {
				break // confirmed by the ledger: nothing left to sync
			}
			// Known only from a notice: keep the control folder, so the
			// ledger can still show that the removal lost.
			peers := memberPeers(v.State, s.Self)
			for _, m := range v.State.SortedMembers() {
				addPeer(m.Device, m.Name)
			}
			d.Folders[CtlFolderID(id)] = ctlFolder(s, id, peers)
		case store.StatusLeaving:
			peers := memberPeers(v.State, s.Self)
			for _, m := range v.State.SortedMembers() {
				addPeer(m.Device, m.Name)
			}
			d.Folders[CtlFolderID(id)] = ctlFolder(s, id, peers)
		}
	}
	for id, name := range candidates {
		addPeer(id, name)
	}
	return d
}

// ledgerAddresses collects, per device, the addresses announced in the
// ledgers of all pools whose members this device syncs with, as long as the
// device is a member there.
func ledgerAddresses(views []PoolView) map[string][]string {
	out := map[string][]string{}
	for _, v := range views {
		switch {
		case v.Local.Status == store.StatusMember, v.Local.Status == store.StatusLeaving,
			v.Local.Status == store.StatusRemoved && v.Local.RemovedNotice != 0:
		default:
			continue
		}
		for dev, addrs := range v.State.Addresses {
			if v.State.IsMember(dev) {
				out[dev] = append(out[dev], addrs...)
			}
		}
	}
	// Each pool caps a device's list, the union across pools must too
	// (spec §3.2): sorted, deduplicated, the first MaxAddresses.
	for dev, addrs := range out {
		out[dev], _ = peeraddr.Filter(addrs)
	}
	return out
}

func (s Settings) addresses(id string, fromLedger map[string][]string) []string {
	if a := s.PeerAddresses[id]; len(a) > 0 {
		return slices.Clone(a)
	}
	out := slices.Clone(fromLedger[id])
	slices.Sort(out)
	return append(slices.Compact(out), "dynamic")
}

func memberPeers(st ledger.PoolState, self string) []string {
	var out []string
	for id := range st.Members {
		if id != self {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func sortedWithout(ids []string, self string) []string {
	out := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == self })
	slices.Sort(out)
	return slices.Compact(out)
}

func folderDevices(ids []string) []syncthing.FolderDevice {
	out := make([]syncthing.FolderDevice, 0, len(ids))
	for _, id := range ids {
		out = append(out, syncthing.FolderDevice{DeviceID: id})
	}
	return out
}

// ctlFolder is the control folder. Device logs are append-only and never
// legitimately deleted by another device, so it ignores remote deletions: a
// log dir wiped on one device (by the user or a cleanup tool) must not wipe
// the pool's control state on every member.
func ctlFolder(s Settings, id string, peers []string) syncthing.Folder {
	return syncthing.Folder{
		ID: CtlFolderID(id), Label: "blackup control", Path: CtlDir(s.PoolsDir, id), Type: "sendreceive",
		Devices: folderDevices(peers), FSWatcherEnabled: true, FSWatcherDelayS: 1, RescanIntervalS: 60,
		Versioning: passiveVersioning(), MaxConflicts: passiveMaxConflicts, IgnoreDelete: true,
	}
}

func dataFolder(s Settings, v PoolView, peers []string) syncthing.Folder {
	return syncthing.Folder{
		ID: DataFolderID(v.Local.ID), Label: v.Local.Name, Path: v.Local.Path, Type: "sendreceive",
		Devices: folderDevices(peers), FSWatcherEnabled: true, FSWatcherDelayS: float64(s.FSWatcherDelayS),
		RescanIntervalS: 3600, Paused: v.Paused,
		MaxConflicts: -1, // never delete a conflict copy: blackup must not lose data
		Versioning:   dataVersioning(v.Local),
	}
}
