package remote

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/version"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// HubVersions is versions.Service on the hub.
type HubVersions interface {
	ServeVersions(ctx context.Context, poolID, rel string) (model.VersionsView, error)
	ServeCatalogue(ctx context.Context, poolID, revision string) (model.CatalogueAnswer, error)
	ServeExport(ctx context.Context, poolID, version string, paths []string, w io.Writer) error
}

// HubNotify is notify.Service on the hub.
type HubNotify interface {
	NotifyStatus(ctx context.Context) (model.NotifyStatusView, error)
	NotifyHistory(ctx context.Context, since time.Time) ([]model.AlarmView, error)
	NotifyAck(ctx context.Context, req model.NotifyAckRequest) (model.NotifyAckResult, error)
}

// Members is pool.Manager on the hub: who is a member of which pool, by the
// hub's own ledger.
type Members interface {
	IsMember(poolID, device string) bool
	PoolsOf(device string) []string
}

// HubBackup is backup.Manager on the hub (Phase-4 spec §4.3).
type HubBackup interface {
	ServeBackupInfo(ctx context.Context, poolIDs []string) (model.HubBackupView, error)
	ServeBackupSet(ctx context.Context, device, by string, req model.HubBackupSetRequest) error
}

// Server answers a client's requests on the hub, for one device at a time
// (spec §7a.6). A device sees the versions of a pool only while it is a
// member of it; of the alarms only those of its pools, the hub-wide ones in
// HubKeys and the hint that it itself was not seen. ack is the only change
// it can make, and only to such an alarm. backup-info shows only the
// device's own pools; backup-set changes one of them, if the hub allows it
// (Phase-4 spec §4.3). Notify and Backup may be nil (the hub runs without
// notifications or backups); Log may be nil.
type Server struct {
	Versions HubVersions
	Notify   HubNotify
	Members  Members
	// Backup answers backup-info and backup-set (nil: not available).
	Backup HubBackup
	// DeviceName names a device in the hub's log, backup log and notice
	// (nil or "": its short ID).
	DeviceName func(device string) string
	// HubKeys are the alarm keys about the hub itself that every client
	// may see (its settings files, its pause, the disk of its state folder).
	HubKeys []string
	Log     *slog.Logger
	// MaxBusy bounds how many listings, catalogues and exports run at once (0:
	// DefaultMaxBusy); more are refused with "busy" (security review L2).
	MaxBusy int

	busyOnce sync.Once
	busy     chan struct{}
}

// DefaultMaxBusy: a listing or catalogue may parse a whole archive index, an
// export streams for long; a few at once serve every real client of a hub.
const DefaultMaxBusy = 3

// enter takes one of the MaxBusy places or refuses at once.
func (s *Server) enter() (leave func(), err error) {
	s.busyOnce.Do(func() {
		n := s.MaxBusy
		if n <= 0 {
			n = DefaultMaxBusy
		}
		s.busy = make(chan struct{}, n)
	})
	select {
	case s.busy <- struct{}{}:
		return func() { <-s.busy }, nil
	default:
		return nil, model.Errorf(model.KindConflict, "the hub is busy with other listings or restores; try again in a minute")
	}
}

// visible are the alarms device may see. Never: other devices' "not seen"
// hints, alarms of pools it is not in (also their disks), alarms the hub
// has from a hub of its own.
func (s *Server) visible(device string, as []model.AlarmView) []model.AlarmView {
	pools := s.Members.PoolsOf(device)
	out := []model.AlarmView{}
	for _, a := range as {
		switch {
		case a.OnHub:
		case a.PoolID != "":
			if slices.Contains(pools, a.PoolID) {
				if a.Code == model.AlarmIgnoredKept { // "here" is the hub, not the client
					a.Text = strings.Replace(a.Text, "They are kept here until ", "They are kept on the hub until ", 1)
				}
				out = append(out, a)
			}
		case a.Key == "stale:"+device || slices.Contains(s.HubKeys, a.Key):
			if strings.HasPrefix(a.Key, "disk:") {
				// its text names the first path checked on that
				// filesystem, which may be another pool's folder (old
				// alarms also have it in the title)
				a.Title, a.Text = "Low disk space on the hub", "the filesystem of the hub's state folder is almost full"
			}
			// a client must not look at or resume itself instead
			switch a.Key {
			case "pause:device":
				a.Text = "Resume it on the hub with 'blackup resume'."
			case "pause:syncthing":
				a.Text = "Syncthing does not run on the hub, so nothing is synced through it. See 'blackup status' on the hub."
			}
			out = append(out, a)
		}
	}
	return out
}

// maxWhoName caps a device name in who (runes).
const maxWhoName = 64

// who names device for people: "laptop (LAPAAAA)", or the short ID alone.
// The name comes from the ledger, where any member may have written it, so
// control and format characters become "?" and it is cut to maxWhoName
// runes before it reaches the hub's notice and backup log (Task 103,
// security review M6).
func (s *Server) who(device string) string {
	short := device[:7]
	if s.DeviceName != nil {
		if n := strings.TrimSpace(s.DeviceName(device)); n != "" {
			n = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					return '?'
				}
				return r
			}, n)
			if r := []rune(n); len(r) > maxWhoName {
				n = string(r[:maxWhoName-1]) + "…"
			}
			return n + " (" + short + ")"
		}
	}
	return short
}

func (s *Server) logf(level slog.Level, msg string, args ...any) {
	if s.Log != nil {
		s.Log.Log(context.Background(), level, msg, args...)
	}
}

// Serve checks the device and the request and writes the answer to w:
// JSON, or for export a tar stream. Refusals are model.KindUsage.
func (s *Server) Serve(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error {
	if !ValidDevice(device) {
		s.logf(slog.LevelWarn, "remote request refused: invalid device id", "op", req.Op)
		return refuse("invalid device id")
	}
	if err := Validate(req); err != nil {
		s.logf(slog.LevelWarn, "remote request refused", "device", device, "err", err)
		return err
	}
	switch req.Op {
	case "versions", "catalogue", "export":
		if s.Members == nil || !s.Members.IsMember(req.Pool, device) {
			s.logf(slog.LevelWarn, "remote request refused: not a member", "device", device, "op", req.Op, "pool", req.Pool)
			return refuse("this device is not a member of that pool")
		}
		if s.Versions == nil {
			return model.Errorf(model.KindNotFound, "versions are not available on the hub")
		}
	default:
		if s.Members == nil || len(s.Members.PoolsOf(device)) == 0 {
			s.logf(slog.LevelWarn, "remote request refused: member of no pool", "device", device, "op", req.Op)
			return refuse("this device is not a member of any pool on the hub")
		}
		switch req.Op {
		case "info":
		case "backup-info", "backup-set":
			if req.Op == "backup-set" && !s.Members.IsMember(req.Pool, device) {
				s.logf(slog.LevelWarn, "remote request refused: not a member", "device", device, "op", req.Op, "pool", req.Pool)
				return refuse("this device is not a member of that pool")
			}
			if s.Backup == nil {
				return model.Errorf(model.KindNotFound, "backups are not available on the hub")
			}
		default:
			if s.Notify == nil {
				return model.Errorf(model.KindNotFound, "notifications are not available on the hub")
			}
		}
	}
	s.logf(slog.LevelInfo, "remote request", "device", device, "op", req.Op, "pool", req.Pool, "version", req.Version)
	if req.Op == "versions" || req.Op == "catalogue" || req.Op == "export" {
		leave, err := s.enter()
		if err != nil {
			s.logf(slog.LevelWarn, "remote request refused: busy", "device", device, "op", req.Op)
			return err
		}
		// an export that waits for the borg slot gives its place back
		// (model.Release); running exports are serialized by the slot
		leave = sync.OnceFunc(leave)
		defer leave()
		ctx = model.WithRelease(ctx, leave)
	}
	switch req.Op {
	case "info":
		return json.NewEncoder(w).Encode(model.HubInfoView{Version: version.Version})
	case "versions":
		v, err := s.Versions.ServeVersions(ctx, req.Pool, req.Path)
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(v)
	case "catalogue":
		a, err := s.Versions.ServeCatalogue(ctx, req.Pool, req.Revision)
		if err != nil {
			return err
		}
		// The client reads no more than this; it is to learn why, instead of
		// giving up in the middle of the answer.
		b, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if len(b) > versions.MaxHubAnswer {
			return versions.ErrTooLarge
		}
		_, err = w.Write(b)
		return err
	case "export":
		paths := req.Paths
		if len(paths) == 1 && paths[0] == "" {
			paths = nil // F12: the pool root is the whole archive
		}
		return s.Versions.ServeExport(ctx, req.Pool, req.Version, paths, w)
	case "backup-info":
		v, err := s.Backup.ServeBackupInfo(ctx, s.Members.PoolsOf(device))
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(v)
	case "backup-set":
		if err := s.Backup.ServeBackupSet(ctx, device, s.who(device), model.HubBackupSetRequest{PoolID: req.Pool, Patch: *req.Patch}); err != nil {
			s.logf(slog.LevelWarn, "remote backup settings refused", "device", device, "pool", req.Pool, "err", err)
			return err
		}
		v, err := s.Backup.ServeBackupInfo(ctx, s.Members.PoolsOf(device))
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(v)
	case "alarms":
		st, err := s.Notify.NotifyStatus(ctx)
		if err != nil {
			return err
		}
		// no channels, targets, devices or config errors: only alarms
		return json.NewEncoder(w).Encode(model.NotifyStatusView{Channels: []model.ChannelView{}, Alarms: s.visible(device, st.Alarms),
			AlarmAfterS: st.AlarmAfterS, DiskMinFreePct: st.DiskMinFreePct, RemindS: st.RemindS, Stale: []model.StaleView{}})
	case "alarm-history":
		as, err := s.Notify.NotifyHistory(ctx, req.Since)
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(s.visible(device, as))
	case "ack":
		return s.ack(ctx, device, req, w)
	}
	return refuse("operation %q is not allowed", req.Op)
}

// ack marks one visible alarm (ID or a unique prefix of at least 4
// characters) or all visible unread ones as read.
func (s *Server) ack(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error {
	st, err := s.Notify.NotifyStatus(ctx)
	if err != nil {
		return err
	}
	vis := s.visible(device, st.Alarms)
	res := model.NotifyAckResult{OnHub: true}
	if req.All {
		for _, a := range vis {
			if a.Acked != nil {
				continue
			}
			r, err := s.Notify.NotifyAck(ctx, model.NotifyAckRequest{ID: a.ID, Local: true})
			if err != nil {
				return err
			}
			res.Acked += r.Acked
		}
		return json.NewEncoder(w).Encode(res)
	}
	var hits []model.AlarmView
	for _, a := range vis {
		if a.ID == req.AlarmID {
			hits = []model.AlarmView{a}
			break
		}
		if strings.HasPrefix(a.ID, req.AlarmID) {
			hits = append(hits, a)
		}
	}
	switch len(hits) {
	case 0:
		return model.Errorf(model.KindNotFound, "no alarm %q", req.AlarmID)
	case 1:
	default:
		return refuse("alarm id %q is ambiguous", req.AlarmID)
	}
	r, err := s.Notify.NotifyAck(ctx, model.NotifyAckRequest{ID: hits[0].ID, Local: true})
	if err != nil {
		return err
	}
	res.Acked = r.Acked
	return json.NewEncoder(w).Encode(res)
}
