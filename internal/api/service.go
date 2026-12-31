// Package api is the local HTTP/JSON interface of the daemon on a unix socket.
// CLI and (later) GUI use Client; the daemon serves a Service.
package api

import (
	"context"
	"io"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/watch"
)

// Service is implemented by pool.Manager (server side) and Client (client side).
type Service interface {
	Status(ctx context.Context) (model.StatusView, error)
	ListPools(ctx context.Context) ([]model.PoolSummary, error)
	CreatePool(ctx context.Context, name, path string, software bool) (model.CreateResult, error)
	JoinPool(ctx context.Context, code, path, name string) (model.PoolSummary, error)
	ShowPool(ctx context.Context, ref string) (model.PoolDetail, error)
	Invite(ctx context.Context, ref string) (string, error)
	OpenPool(ctx context.Context, ref string) error
	ClosePool(ctx context.Context, ref string) error
	LeavePool(ctx context.Context, ref string) (model.LeaveResult, error)
	RemoveMember(ctx context.Context, ref, device string) error
	Ignores(ctx context.Context, ref string) ([]string, error)
	SetIgnores(ctx context.Context, ref string, patterns []string) ([]string, error)
	AddIgnores(ctx context.Context, ref string, patterns []string) ([]string, error)
	RemoveIgnores(ctx context.Context, ref string, patterns []string) ([]string, error)
	// Conflicts lists the conflict copies of a pool with both sides' stats.
	Conflicts(ctx context.Context, ref string) (model.ConflictsView, error)
	// ConflictDiff shows one conflict copy against its current file.
	ConflictDiff(ctx context.Context, ref, path string) (model.ConflictDiffView, error)
	// ResolveConflicts keeps the current file or the copy for each item.
	ResolveConflicts(ctx context.Context, ref string, req model.ResolveRequest) (model.ResolveResult, error)
	// Pending lists what this device (device "") or a member still needs
	// of the pool, at most limit files (limit <= 0: all).
	Pending(ctx context.Context, ref, device string, limit int) (model.PendingView, error)
	// History returns the pool's locally recorded change history, newest
	// first.
	History(ctx context.Context, ref string, q model.HistoryQuery) ([]model.HistoryEntry, error)
	// Stats reports this device's traffic per device.
	Stats(ctx context.Context) (model.StatsView, error)
	// PoolStats reports a pool's changes per day and its members' sync
	// state.
	PoolStats(ctx context.Context, ref string) (model.PoolStatsView, error)
	// PoolEvents shows the pool's ledger in total order, newest first, along
	// with whether each event took effect (limit <= 0: all).
	PoolEvents(ctx context.Context, ref string, limit int) ([]model.PoolEvent, error)
	// SetPoolSettings changes a pool's local settings (keep-versions).
	SetPoolSettings(ctx context.Context, ref string, p model.PoolSettingsPatch) (model.PoolSettings, error)
	SetDeviceName(ctx context.Context, name string) error
	DeviceAddresses(ctx context.Context) (model.AddressesView, error)
	SetDeviceAddresses(ctx context.Context, addrs []string) (model.AddressesView, error)
	// GitSettings reads the global Git settings synced repositories need;
	// ApplyGitSettings sets them (API level 4).
	GitSettings(ctx context.Context) (model.GitSettingsView, error)
	ApplyGitSettings(ctx context.Context) (model.GitSettingsView, error)
}

// BackupService runs backups on this device (Phase-3 spec §7); it is
// implemented by backup.Manager.
type BackupService interface {
	BackupInit(ctx context.Context, req model.BackupInitRequest) (model.BackupInitResult, error)
	BackupEnable(ctx context.Context, ref string) (model.BackupEnableResult, error)
	BackupDisable(ctx context.Context, ref string) error
	BackupSet(ctx context.Context, req model.BackupSetRequest) (model.BackupSettingsView, error)
	BackupStatus(ctx context.Context, ref string) ([]model.BackupStatusView, error)
	BackupRun(ctx context.Context, req model.BackupRunRequest) (model.BackupStatusView, error)
	BackupLog(ctx context.Context, ref string, q model.BackupLogQuery) ([]model.BackupRunView, error)
	BackupEnv(ctx context.Context, ref string) (model.BackupEnvView, error)
	BackupReindex(ctx context.Context, ref string) (model.BackupStatusView, error)
	// RemoteSettingsStatus and SetRemoteSettings manage whether pool
	// members may change their pools' backup settings from their devices
	// (Phase-4 spec §4.3); only the local API reaches them.
	RemoteSettingsStatus(ctx context.Context) (model.RemoteSettingsView, error)
	SetRemoteSettings(ctx context.Context, req model.RemoteSettingsRequest) (model.RemoteSettingsView, error)
}

// NotifyService manages alarms and notification channels (spec §6, §7.7);
// it is implemented by notify.Service.
type NotifyService interface {
	NotifyStatus(ctx context.Context) (model.NotifyStatusView, error)
	// NotifyHistory lists alarms raised since then (zero: all), resolved
	// ones too, newest first.
	NotifyHistory(ctx context.Context, since time.Time) ([]model.AlarmView, error)
	NotifyAck(ctx context.Context, req model.NotifyAckRequest) (model.NotifyAckResult, error)
	NotifySet(ctx context.Context, req model.NotifySetRequest) (model.NotifySetResult, error)
	// NotifyTest sends a test message to one channel ("": every enabled one).
	NotifyTest(ctx context.Context, channel string) ([]model.ChannelTestResult, error)
}

// VersionService lists and restores file versions (spec §7a); it is
// implemented by versions.Service.
type VersionService interface {
	// Versions lists a file's versions or a folder's points in time.
	Versions(ctx context.Context, req model.VersionsRequest) (model.VersionsView, error)
	// The explorer (API level 6): States lists the points in time at which the
	// whole pool is known, Browse a folder or the hits of a search, now or at
	// such a point, and PathHistory the versions of a file or the states in
	// which a folder changed.
	States(ctx context.Context, req model.StatesRequest) (model.StatesView, error)
	Browse(ctx context.Context, req model.BrowseRequest) (model.BrowseView, error)
	PathHistory(ctx context.Context, req model.PathHistoryRequest) (model.PathHistoryView, error)
	// Restore brings paths back to an earlier state (waits for a running
	// backup as long as ctx allows).
	Restore(ctx context.Context, req model.RestoreRequest) (model.RestoreSummary, error)
	// API level 6: RestorePreview says what Restore would do. RestoreStart
	// starts one that does not end with its request; RestoreJob is the one of a
	// pool that runs now, or the last one, and RestoreCancel ends it. In a pool
	// only one restore runs at a time, started either way.
	RestorePreview(ctx context.Context, req model.RestoreRequest) (model.RestorePreview, error)
	RestoreStart(ctx context.Context, req model.RestoreRequest) (model.RestoreJob, error)
	RestoreJob(ctx context.Context, pool string) (model.RestoreJob, error)
	RestoreCancel(ctx context.Context, pool string) (model.RestoreJob, error)
	// RemoteShow, RemoteSet and RemoteClear manage the hub this device asks
	// (spec §7a.6, `blackup backup remote`).
	RemoteShow(ctx context.Context) (model.RemoteView, error)
	RemoteSet(ctx context.Context, target string) (model.RemoteView, error)
	RemoteClear(ctx context.Context) error

	// HubBackupInfo and HubBackupSet ask this device's hub about the
	// backups of its pools and change their settings there (Phase-4 spec
	// §4.3).
	HubBackupInfo(ctx context.Context) (model.HubBackupView, error)
	HubBackupSet(ctx context.Context, req model.HubBackupSetRequest) (model.HubBackupView, error)
	// HubInfo asks the hub which version it runs (API level 4).
	HubInfo(ctx context.Context) (model.HubInfoView, error)
	// RemoteServe answers a client's request on the hub (`blackup
	// remote-serve`): JSON or, for export, a tar stream.
	RemoteServe(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error
}

// UpdateService looks for new releases (API level 4); it is implemented by
// update.Checker.
type UpdateService interface {
	// UpdateInfo is the last result, UpdateCheck asks for a new one.
	UpdateInfo(ctx context.Context) (model.UpdateView, error)
	UpdateCheck(ctx context.Context) (model.UpdateView, error)
	UpdateSettings(ctx context.Context, req model.UpdateSettingsRequest) (model.UpdateView, error)
}

// PauseService pauses and resumes this device (API level 5); it is
// implemented by pause.Service. A second call changes nothing but the end.
type PauseService interface {
	// Pause lasts until the given time, nil: until resumed.
	Pause(ctx context.Context, until *time.Time) (model.PauseView, error)
	Resume(ctx context.Context) (model.PauseView, error)
}

// Full is everything the CLI (and later the GUI) can ask the daemon.
type Full interface {
	Service
	BackupService
	NotifyService
	VersionService
	UpdateService
	PauseService
}

// WatchService hands out watch subscriptions (Phase-4 spec §4.1); it is
// implemented by *watch.Hub.
type WatchService interface {
	Subscribe() (*watch.Subscription, error)
}

// Services are the parts the daemon serves; a nil part answers "not
// available".
type Services struct {
	Pool     Service
	Backup   BackupService
	Notify   NotifyService
	Versions VersionService
	Update   UpdateService
	Pause    PauseService
	// Watch serves GET /v1/watch; nil answers not_found.
	Watch WatchService
	// OnChange, if set, is called after every successful POST, PUT or
	// DELETE, so watchers learn about changes made through the API at once.
	// The raw POST /v1/remote/serve does not call it (its changes are
	// noticed at the next reconcile tick).
	OnChange func()
}

type empty struct{}
