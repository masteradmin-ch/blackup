// Package daemon wires config, Syncthing, the pool manager and the local API.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/pathguard"
	"github.com/masteradmin-ch/blackup/internal/pause"
	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/remote"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/update"
	"github.com/masteradmin-ch/blackup/internal/version"
	"github.com/masteradmin-ch/blackup/internal/versions"
	"github.com/masteradmin-ch/blackup/internal/watch"
)

// The daemon serves the pool manager over the local API and feeds it the
// change events for the history.
var (
	_ api.Service = (*pool.Manager)(nil)
	_ Recorder    = (*pool.Manager)(nil)
)

const (
	apiShutdownTimeout = 5 * time.Second
	kickDebounce       = 300 * time.Millisecond
)

// syncthingReadyTimeout is a var (not a const) so tests can shrink it instead
// of waiting out the real timeout when exercising the startup failure path.
var syncthingReadyTimeout = 90 * time.Second

// Connection priorities (lower wins). Syncthing prefers TCP by default, but
// TCP only notices a dead connection after a fixed 300 s + 150 s, so a peer
// whose IP changed stayed offline for 5 to 7.5 minutes. QUIC notices after
// 30 s and can migrate, so blackup ranks it above TCP on LAN and WAN. TCP is
// set explicitly so the order does not depend on Syncthing's defaults; with
// UDP blocked Syncthing still falls back to TCP. Measured 18.10.2026:
// reconnect median 2 s with QUIC vs 280 to 370 s with TCP, for about 10 %
// less throughput.
const (
	connPriorityQuicLan = 5
	connPriorityTcpLan  = 10
	connPriorityQuicWan = 15
	connPriorityTcpWan  = 30
	// connPriorityUpgradeThreshold 0 lets any better-ranked connection
	// replace the current one (pinned to the measured setup).
	connPriorityUpgradeThreshold = 0
)

// SyncthingOptions maps blackup's config onto Syncthing's global options.
func SyncthingOptions(cfg config.Config) map[string]any {
	o := map[string]any{
		"listenAddresses":       cfg.ListenAddresses,
		"globalAnnounceEnabled": !cfg.DisableGlobalDiscovery,
		"localAnnounceEnabled":  !cfg.DisableLocalDiscovery,
		"relaysEnabled":         !cfg.DisableRelays,
		"natEnabled":            !cfg.DisableNAT,
		"urAccepted":            -1,
		"autoUpgradeIntervalH":  0,
		"startBrowser":          false,
		"crashReportingEnabled": false,

		"connectionPriorityQuicLan":          connPriorityQuicLan,
		"connectionPriorityTcpLan":           connPriorityTcpLan,
		"connectionPriorityQuicWan":          connPriorityQuicWan,
		"connectionPriorityTcpWan":           connPriorityTcpWan,
		"connectionPriorityUpgradeThreshold": connPriorityUpgradeThreshold,
	}
	if cfg.ReconnectIntervalS > 0 {
		o["reconnectionIntervalS"] = cfg.ReconnectIntervalS
	}
	return o
}

// Run starts everything and blocks until ctx is cancelled. On the way out it
// closes the API socket, stops the reconcile loop and event watcher, and
// terminates Syncthing (SIGTERM, then SIGKILL after a grace period).
//
// The API socket is claimed first so a second daemon for the same
// BLACKUP_HOME fails with api.ErrDaemonRunning before it can touch the
// Syncthing home; until Syncthing is ready, requests get a "starting" error.
// While this device is paused Syncthing is not started and not waited for
// (see engine).
func Run(ctx context.Context, paths config.Paths, log *slog.Logger) error {
	log.Info("blackup daemon starting", "version", version.Version,
		"config", paths.ConfigFile, "state_dir", paths.StateDir(),
		"syncthing_home", paths.SyncthingHome, "pools_dir", paths.PoolsDir, "socket", paths.Socket)
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return startupErr(ctx, err)
	}
	stVersion, err := syncthing.CheckVersion(ctx, cfg.SyncthingPath)
	if err != nil {
		return startupErr(ctx, err)
	}
	for _, dir := range []string{paths.StateDir(), paths.PoolsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return startupErr(ctx, err)
		}
	}
	// Taken before the socket check: dialing the socket, removing a dead
	// leftover and listening again is not atomic, so two daemons started at
	// the same instant could otherwise both pass it.
	releaseLock, err := acquireLock(paths.StateDir())
	if err != nil {
		return startupErr(ctx, err)
	}
	defer releaseLock()
	ln, err := api.Listen(paths.Socket)
	if err != nil {
		return startupErr(ctx, err)
	}
	log.Info("api listening", "socket", paths.Socket)
	gate := &startingGate{}
	httpSrv := &http.Server{Handler: gate, ReadHeaderTimeout: 10 * time.Second}
	serveDone := make(chan struct{})
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Error("api server failed", "err", err)
		}
		close(serveDone)
	}()
	stopAPI := sync.OnceFunc(func() {
		sctx, cancel := context.WithTimeout(context.Background(), apiShutdownTimeout)
		defer cancel()
		if err := httpSrv.Shutdown(sctx); err != nil {
			httpSrv.Close()
		}
		<-serveDone
	})
	defer stopAPI()

	if err := syncthing.EnsureHome(ctx, cfg.SyncthingPath, paths.SyncthingHome); err != nil {
		return startupErr(ctx, err)
	}
	kick := make(chan struct{}, 1)
	pz := pause.Open(paths.PauseFile(), time.Now, log.With("component", "pause"))
	// Syncthing's GUI/REST API listens only on a unix socket inside the
	// 0700 home, never on TCP (see syncthing.Supervisor). The client asks
	// the supervisor for the current API key on every single request, since
	// the supervisor generates a fresh key on every (re)start.
	sup := &syncthing.Supervisor{Bin: cfg.SyncthingPath, Home: paths.SyncthingHome, Log: log.With("component", "syncthing")}
	client := syncthing.NewUnixClient(sup.GUISocket(), sup.APIKey)
	var mgr *pool.Manager // made below, before eng.run calls it
	eng := newEngine(&engine{
		sup: sup, client: client, options: SyncthingOptions(cfg),
		paused: pz.Active, until: func() *time.Time { return pz.View().Until }, expire: pz.Expire,
		started: func() { mgr.SyncthingStarted() }, changed: func() { nudge(kick) },
		log: log.With("component", "engine"),
	})
	pauseView := func() model.PauseView { return eng.pauseView(pz.View()) }
	// From the certificate, before Syncthing starts: the pools need it to write
	// the ignores first, and connect compares it with who answers.
	if eng.self, err = syncthing.DeviceIDOf(ctx, cfg.SyncthingPath, paths.SyncthingHome); err != nil {
		return startupErr(ctx, fmt.Errorf("verify syncthing device id: %w", err))
	}
	startPaused := pz.Active()
	// A pause that ran out while the daemon was off ends like any other: the
	// engine stores its end and starts Syncthing. Here it is only looked at: if
	// this start fails, the next one must find it again.
	afterPause := startPaused || pz.RanOut()
	if afterPause {
		// Syncthing is first started, and then checked, when the pause ends.
		sup.Suspend(ctx)
		eng.set(engineStopped, nil)
	}
	self := eng.self
	st, err := store.Open(paths.StateFile)
	if err != nil {
		return startupErr(ctx, err)
	}
	rules, err := machineRules(paths)
	if err != nil {
		return startupErr(ctx, err)
	}
	// conflicts is created below, after the manager it counts with; the hook
	// only runs from API handlers, which are served after that.
	var conflicts *watch.Throttled[map[string]model.ConflictCount]
	mgr = pool.NewManager(pool.Deps{
		Self: self, Config: cfg, ConfigPath: paths.ConfigFile, Paths: paths, Store: st, Rules: rules, API: client,
		Kick:               func() { nudge(kick) },
		SyncthingState:     func() model.SyncthingView { return eng.view(stVersion) },
		OnConflictsChanged: func() { conflicts.Refresh() },
		Pause:              pauseView, Paused: pz.Active, ResumedAt: pz.ResumedAt, Ready: eng.ready,
		Log: log.With("component", "pool"),
	})
	// Syncthing scans as soon as it starts, before the first tick could give it
	// the ignores.
	sup.Before = mgr.WriteIgnores
	supCtx, stopSup := context.WithCancel(context.Background())
	supDone := make(chan struct{})
	go func() { sup.Run(supCtx); close(supDone) }()
	defer func() { stopSup(); <-supDone }() // also on early error returns
	if !afterPause {
		if err := eng.connect(ctx); err != nil {
			return startupErr(ctx, err)
		}
		eng.open()
	}
	// Notifications come before the backup manager, which reports its
	// alarms into their Center. Like backup, they never stop the daemon: a
	// broken notify.json or alarms.jsonl is handled inside the service; only
	// an unusable notify/ folder leaves the daemon without notifications.
	// Notifications ask the hub through the version service, which is
	// made below; they call it only at run time (spec §6.4 "Vom Client").
	var vs *versions.Service
	nt, err := newNotify(notify.Deps{
		Dir: paths.NotifyDir(), DeviceName: cfg.DeviceName, Devices: mgr, DiskPaths: diskPaths(paths, mgr), Aside: mgr.AsideSets,
		Hub:   notifyHub(func() *versions.Service { return vs }),
		Pause: pauseView, ResumedAt: func() time.Time { return eng.later(pz.ResumedAt()) },
		Log: log.With("component", "notify"),
	})
	if err != nil {
		log.Error("notifications are off: cannot start the notification service", "err", err)
	}
	// Sync matters more than backup: a backup manager that cannot start
	// (its state folder is unusable) leaves the daemon without backups. A
	// broken backup.json is handled inside the manager, which then answers
	// every call with the reason.
	bkDeps := backup.Deps{
		Files: backup.Files{Dir: paths.BackupDir()}, Pools: mgr, BorgBin: cfg.BorgPath, SSHPath: cfg.SSHPath,
		Paused: pz.Active, ResumedAt: pz.ResumedAt, Ready: eng.ready,
		Log: log.With("component", "backup"),
	}
	if nt != nil { // a typed nil *Center would slip past backup's nil check
		bkDeps.Alarms, bkDeps.AlarmAfter = nt.Center(), nt.AlarmAfter
		bkDeps.Notice = nt.Notice
		bkDeps.AlarmActive = alarmActive(nt.Center())
	}
	bk, err := backup.NewManager(bkDeps)
	if err != nil {
		log.Error("backups are off: cannot start the backup manager", "err", err)
	}
	svcs := services(mgr, bk, nt)
	var wh *watch.Hub // created below; jobs start with the API
	vs = versions.NewService(versions.Deps{Pools: mgr, Tree: mgr.PoolTree, File: mgr.PoolFile, Backup: archivesOf(bk), RestoreDir: cfg.RestoreDir,
		WatcherDelay: time.Duration(cfg.FSWatcherDelayS) * time.Second,
		FreeSpace:    freeSpace, Paused: pz.Active, Conflicts: func(id string) int { v, _ := conflicts.Value(); return v[id].Copies },
		JobEnded: func() { wh.Trigger() },
		Self:     self, DeviceName: cfg.DeviceName, RemoteDir: paths.RemoteDir(), KeyFile: paths.RemoteKey, CatalogueDir: paths.CatalogueDir(),
		Dial: func(target, key string) func(context.Context, model.RemoteRequest, io.Writer) error {
			return (&remote.Client{SSH: cfg.SSHPath, Target: target, Key: key}).Call
		},
		Log: log.With("component", "versions")})
	hub := hubServer(vs, nt, bk, mgr, log.With("component", "remote"))
	hub.HubKeys = hubAlarmKeys(paths.StateDir(), notify.StatDisk)
	vs.SetServe(hub.Serve)
	svcs.Versions = vs
	// The API triggers the watchers itself after every change.
	svcs.Pause = pause.Service{Store: pz, View: pauseView, Changed: func(ctx context.Context) { eng.settle(ctx); nudge(kick) }}
	// Watchers (the GUI) learn about changes by push (Phase-4 spec §4.1):
	// after every reconcile tick, every change through the API and every
	// alarm change. Conflict copies are counted in the background, at most
	// once per conflictMinInterval.
	conflicts = newConflictCounts(mgr.ConflictCounts, func() { wh.Trigger() })
	wd := watchDeps{Status: mgr.Status, Conflicts: conflicts.Value, Alarms: func() []model.AlarmView { return []model.AlarmView{} }}
	if nt != nil {
		wd.Alarms = nt.LocalAlarms
	}
	if bk != nil {
		wd.Backup = func(ctx context.Context) ([]model.BackupStatusView, error) { return bk.BackupStatus(ctx, "") }
	}
	up := update.NewChecker(update.CheckerDeps{
		Current: version.Version, File: paths.UpdateFile(), Source: update.DefaultSource(os.Getenv),
		Enabled: mgr.UpdateCheckOn, SetEnabled: mgr.SetUpdateCheck, OnChange: func() { wh.Trigger() },
		Managed: func() string { return update.ManagedBy(paths.ManagedFile()) },
		Log:     log.With("component", "update"),
	})
	svcs.Update = up
	wd.Update = func() model.UpdateView { v, _ := up.UpdateInfo(ctx); return v }
	wh = watch.New(watchSource(wd), watch.Options{Log: log.With("component", "watch")})
	if nt != nil {
		nt.Center().SetOnChange(wh.Trigger)
	}
	svcs.Watch, svcs.OnChange = wh, wh.Trigger
	gate.open(api.NewServer(svcs, log.With("component", "api")).Handler())

	// The backup loop runs on every device, set up for backups or not: it
	// also serves `blackup backup run`. Its context ends before the API
	// stops, so a running borg gets SIGINT and waiting requests get their
	// answer instead of a dropped connection.
	bkCtx, stopBackup := context.WithCancel(ctx)
	defer stopBackup()
	// The notification loop (checks, outbox, Kuma) ends right after the
	// backup loop, before the API: what it has not sent yet is sent after the
	// next start (alarms.jsonl).
	ntCtx, stopNotify := context.WithCancel(ctx)
	defer stopNotify()
	var watchers sync.WaitGroup
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	watchers.Go(func() { conflicts.Run(watchCtx) })
	watchers.Go(func() { wh.Run(watchCtx) })
	watchers.Go(func() { up.Run(watchCtx) })
	watchers.Go(func() { vs.SweepWork(watchCtx) })
	if bk != nil {
		watchers.Go(func() { bk.Loop(bkCtx, cfg.BackupTick()) })
	}
	if nt != nil {
		watchers.Go(func() { nt.Loop(ntCtx, cfg.NotifyTick()) })
	}
	restarts := func() int { return sup.State().Restarts }
	watchers.Go(func() {
		perRun(ctx, client, func(ctx context.Context) { WatchEvents(ctx, client, kick, restarts, log.With("component", "events")) })
	})
	watchers.Go(func() {
		losses := func() int { s := sup.State(); return s.Restarts + s.Kills }
		watchHistory(ctx, client, mgr, losses, log.With("component", "history"))
	})
	watchers.Go(func() { eng.run(ctx) })
	log.Info("blackup daemon running", "device", self, "socket", paths.Socket, "syncthing", stVersion, "paused", startPaused)
	RunLoop(ctx, afterTick{Ticker: mgr, after: func() {
		pokeConflicts(conflicts, pz.Active)
		wh.Trigger()
		vs.SweepCopies(mgr.MemberPools())
	}}, kick, cfg.ReconcileInterval(), kickDebounce, log)
	log.Info("blackup daemon stopping")
	mgr.FlushStats()
	stopBackup() // first: borg gets SIGINT, queued manual runs are answered
	stopNotify() // then: no more checks or sends
	stopWatch()
	wh.Close() // ends every watch stream now; http.Server.Shutdown would wait for them (Review Focus 3)
	vs.Close() // no request may wait for the hub; restores that run as jobs end
	stopAPI()  // no new requests while the loop, watcher and Syncthing go down
	if bk != nil {
		// borg started by a request (enable, reindex, a restore) got SIGINT
		// when stopAPI cut its request; no borg may outlive the daemon.
		waitBorgIdle(bk, borgStopTimeout, log)
	}
	watchers.Wait()
	return nil
}

// freeSpace is what a user may still write to the file system of dir.
func freeSpace(dir string) (int64, error) {
	d, err := notify.StatDisk(dir)
	return int64(min(d.Free, math.MaxInt64)), err
}

// newNotify is a var only for tests.
var newNotify = notify.NewService

// borgStopTimeout bounds the wait for borg at shutdown: after SIGINT borg
// gets borg.Exec's kill delay (30 s) before SIGKILL, plus a little margin.
const borgStopTimeout = 35 * time.Second

// waitBorgIdle waits until no borg of this device runs, at most timeout.
func waitBorgIdle(b interface{ Busy() (backup.BorgJob, bool) }, timeout time.Duration, log *slog.Logger) {
	deadline := time.Now().Add(timeout)
	for {
		job, busy := b.Busy()
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			log.Warn("borg still running at shutdown; giving up waiting", "op", job.Op, "pool", job.Pool, "since", job.Since, "waited", timeout)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// poolLister is pool.Manager as diskPaths needs it.
type poolLister interface {
	BackupPools(ctx context.Context) ([]model.BackupPool, error)
}

// diskPaths lists what the disk check watches (spec §6.5): the state
// folder and the folders of all member pools.
func diskPaths(paths config.Paths, pools poolLister) func(ctx context.Context) []string {
	return func(ctx context.Context) []string {
		out := []string{paths.StateDir()}
		// BackupPools reports Syncthing trouble only through Complete; if it
		// ever fails, ps is empty and the state folder is still checked.
		ps, _ := pools.BackupPools(ctx)
		for _, p := range ps {
			if p.Member {
				out = append(out, p.Path)
			}
		}
		return out
	}
}

// services puts only the managers that exist into api.Services: a typed nil
// pointer in an interface field would slip past api.need.
func services(pm *pool.Manager, bk *backup.Manager, nt *notify.Service) api.Services {
	s := api.Services{Pool: pm}
	if bk != nil {
		s.Backup = bk
	}
	if nt != nil {
		s.Notify = nt
	}
	return s
}

// notifyHub is how notifications ask this device's hub: through the version
// service, which knows whether one is set up (configured false otherwise).
func notifyHub(vs func() *versions.Service) func(ctx context.Context, req model.RemoteRequest, w io.Writer) (bool, error) {
	return func(ctx context.Context, req model.RemoteRequest, w io.Writer) (bool, error) {
		v := vs()
		if v == nil {
			return false, nil
		}
		err := v.HubCall(ctx, req, w)
		if errors.Is(err, versions.ErrNoHub) {
			return false, nil
		}
		return true, err
	}
}

// hubMembers is pool.Manager as the hub server needs it.
type hubMembers interface {
	remote.Members
	DeviceName(device string) string
}

// hubServer answers the clients of this device when it is their hub
// (`blackup remote-serve`); without notifications or backups their fields
// stay nil (not a typed nil pointer).
func hubServer(vs *versions.Service, nt *notify.Service, bk *backup.Manager, mgr hubMembers, log *slog.Logger) *remote.Server {
	s := &remote.Server{Versions: vs, Log: log}
	if mgr != nil {
		s.Members, s.DeviceName = mgr, mgr.DeviceName
	}
	if nt != nil {
		s.Notify = nt
	}
	if bk != nil {
		s.Backup = bk
	}
	return s
}

// hubAlarmKeys are the alarms about the hub itself that its clients may
// see (I4): its broken settings files, its long pause or a Syncthing that did
// not come back after one (they concern every client) and the disk of its
// state folder
// (notify keys disk alarms by the filesystem's mount point).
func hubAlarmKeys(stateDir string, stat func(string) (notify.Disk, error)) []string {
	keys := []string{"backup:config-file", "notify:config-file", "notify:alarm-log", "pause:device", "pause:syncthing"}
	if d, err := stat(stateDir); err == nil && d.ID != "" {
		keys = append(keys, "disk:"+d.ID)
	}
	return keys
}

// alarmActive asks the alarm center, which keeps them across restarts.
func alarmActive(c *notify.Center) func(key string) bool {
	return func(key string) bool {
		return slices.ContainsFunc(c.Active(), func(a notify.Alarm) bool { return a.Key == key })
	}
}

// archivesOf is the backup manager as the version service sees it; nil
// (not a typed nil pointer) when this daemon runs without one.
func archivesOf(bk *backup.Manager) versions.Archives {
	if bk == nil {
		return nil
	}
	return bk
}

// startingGate answers every request with a "starting" error until open
// hands it the real API handler.
type startingGate struct{ h atomic.Pointer[http.Handler] }

func (g *startingGate) open(h http.Handler) { g.h.Store(&h) }

func (g *startingGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h := g.h.Load(); h != nil {
		(*h).ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(model.Error{
		Kind:    model.KindInternal,
		Message: model.DaemonStartingMessage,
	})
}

// startupErr turns a startup error into a clean nil return when ctx was
// already cancelled (e.g. SIGTERM arriving while blackup is still starting
// up): systemd then sees a normal stop (exit code 0) instead of a failure
// that happens to be nothing but "context canceled".
func startupErr(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil {
		return nil
	}
	return err
}

func machineRules(paths config.Paths) (pathguard.Rules, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return pathguard.Rules{}, err
	}
	h, err := pathguard.Normalize(home)
	if err != nil {
		return pathguard.Rules{}, err
	}
	s, err := pathguard.Normalize(paths.StateDir())
	if err != nil {
		return pathguard.Rules{}, err
	}
	return pathguard.Rules{Home: h, StateDir: s}, nil
}
