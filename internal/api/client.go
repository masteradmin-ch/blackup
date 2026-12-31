package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

var ErrUnreachable = errors.New("blackup daemon is not reachable")

// Client talks to the daemon over its unix socket.
type Client struct{ hc *http.Client }

var _ Full = (*Client)(nil)

func NewClient(socket string) *Client {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}}
	return &Client{hc: &http.Client{Transport: tr}}
}

func (c *Client) call(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://blackup"+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	for _, n := range resp.Header.Values(noteHeader) {
		if t, err := url.QueryUnescape(n); err == nil {
			model.AddNote(ctx, t)
		}
	}
	if resp.StatusCode >= 300 {
		return errorOf(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// errorOf reads the typed error of a failed response.
func errorOf(resp *http.Response) error {
	var e model.Error
	if json.NewDecoder(resp.Body).Decode(&e) != nil || e.Kind == "" {
		e = model.Error{Kind: model.KindInternal, Message: resp.Status}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			// the daemon's own errors are JSON; this one is from its router
			e.Message = "the running daemon is older than this program and does not know this request; restart the daemon"
		}
	}
	return &e
}

func poolPath(ref string, suffix string) string { return "/v1/pools/" + url.PathEscape(ref) + suffix }

func (c *Client) Status(ctx context.Context) (out model.StatusView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/status", nil, &out)
	return
}

func (c *Client) ListPools(ctx context.Context) (out []model.PoolSummary, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/pools", nil, &out)
	return
}

func (c *Client) CreatePool(ctx context.Context, name, path string, software bool) (out model.CreateResult, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/pools", model.CreatePoolRequest{Name: name, Path: path, Software: software}, &out)
	return
}

func (c *Client) JoinPool(ctx context.Context, code, path, name string) (out model.PoolSummary, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/join", model.JoinRequest{Code: code, Path: path, Name: name}, &out)
	return
}

func (c *Client) ShowPool(ctx context.Context, ref string) (out model.PoolDetail, err error) {
	err = c.call(ctx, http.MethodGet, poolPath(ref, ""), nil, &out)
	return
}

func (c *Client) Invite(ctx context.Context, ref string) (string, error) {
	var out model.InviteView
	err := c.call(ctx, http.MethodGet, poolPath(ref, "/invite"), nil, &out)
	return out.Code, err
}

func (c *Client) OpenPool(ctx context.Context, ref string) error {
	return c.call(ctx, http.MethodPost, poolPath(ref, "/open"), nil, nil)
}

func (c *Client) ClosePool(ctx context.Context, ref string) error {
	return c.call(ctx, http.MethodPost, poolPath(ref, "/close"), nil, nil)
}

func (c *Client) LeavePool(ctx context.Context, ref string) (model.LeaveResult, error) {
	var out model.LeaveResult
	err := c.call(ctx, http.MethodPost, poolPath(ref, "/leave"), nil, &out)
	return out, err
}

func (c *Client) RemoveMember(ctx context.Context, ref, device string) error {
	return c.call(ctx, http.MethodPost, poolPath(ref, "/remove"), model.RemoveMemberRequest{Device: device}, nil)
}

func (c *Client) patterns(ctx context.Context, method, path string, in []string) ([]string, error) {
	var out model.IgnorePatterns
	var body any
	if in != nil {
		body = model.IgnorePatterns{Patterns: in}
	}
	err := c.call(ctx, method, path, body, &out)
	return out.Patterns, err
}

func (c *Client) SetPoolSettings(ctx context.Context, ref string, p model.PoolSettingsPatch) (out model.PoolSettings, err error) {
	err = c.call(ctx, http.MethodPost, poolPath(ref, "/settings"), p, &out)
	return
}

func (c *Client) Ignores(ctx context.Context, ref string) ([]string, error) {
	return c.patterns(ctx, http.MethodGet, poolPath(ref, "/ignores"), nil)
}

func (c *Client) SetIgnores(ctx context.Context, ref string, p []string) ([]string, error) {
	return c.patterns(ctx, http.MethodPut, poolPath(ref, "/ignores"), nonNil(p))
}

func (c *Client) AddIgnores(ctx context.Context, ref string, p []string) ([]string, error) {
	return c.patterns(ctx, http.MethodPost, poolPath(ref, "/ignores/add"), nonNil(p))
}

func (c *Client) RemoveIgnores(ctx context.Context, ref string, p []string) ([]string, error) {
	return c.patterns(ctx, http.MethodPost, poolPath(ref, "/ignores/remove"), nonNil(p))
}

func (c *Client) Conflicts(ctx context.Context, ref string) (out model.ConflictsView, err error) {
	err = c.call(ctx, http.MethodGet, poolPath(ref, "/conflicts"), nil, &out)
	return
}

// ConflictDiff and ResolveConflicts call the routes the daemon serves from
// API level 3 on.
func (c *Client) ConflictDiff(ctx context.Context, ref, path string) (out model.ConflictDiffView, err error) {
	err = c.call(ctx, http.MethodGet, poolPath(ref, "/conflicts/diff")+"?path="+url.QueryEscape(path), nil, &out)
	return
}

func (c *Client) ResolveConflicts(ctx context.Context, ref string, req model.ResolveRequest) (out model.ResolveResult, err error) {
	err = c.call(ctx, http.MethodPost, poolPath(ref, "/conflicts/resolve"), req, &out)
	return
}

func (c *Client) SetDeviceName(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodPut, "/v1/device/name", model.DeviceNameRequest{Name: name}, nil)
}

func (c *Client) Pending(ctx context.Context, ref, device string, limit int) (out model.PendingView, err error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if device != "" {
		q.Set("device", device)
	}
	err = c.call(ctx, http.MethodGet, poolPath(ref, "/pending")+"?"+q.Encode(), nil, &out)
	return
}

func (c *Client) History(ctx context.Context, ref string, hq model.HistoryQuery) (out []model.HistoryEntry, err error) {
	q := url.Values{"limit": {strconv.Itoa(hq.Limit)}}
	if !hq.Since.IsZero() {
		q.Set("since", hq.Since.UTC().Format(time.RFC3339Nano))
	}
	if hq.Device != "" {
		q.Set("device", hq.Device)
	}
	if hq.Path != "" {
		q.Set("path", hq.Path)
	}
	err = c.call(ctx, http.MethodGet, poolPath(ref, "/history")+"?"+q.Encode(), nil, &out)
	return
}

func (c *Client) Stats(ctx context.Context) (out model.StatsView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/stats", nil, &out)
	return
}

func (c *Client) PoolStats(ctx context.Context, ref string) (out model.PoolStatsView, err error) {
	err = c.call(ctx, http.MethodGet, poolPath(ref, "/stats"), nil, &out)
	return
}

func (c *Client) PoolEvents(ctx context.Context, ref string, limit int) (out []model.PoolEvent, err error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	err = c.call(ctx, http.MethodGet, poolPath(ref, "/events")+"?"+q.Encode(), nil, &out)
	return
}

func (c *Client) DeviceAddresses(ctx context.Context) (out model.AddressesView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/device/addresses", nil, &out)
	return
}

func (c *Client) SetDeviceAddresses(ctx context.Context, a []string) (out model.AddressesView, err error) {
	err = c.call(ctx, http.MethodPut, "/v1/device/addresses", model.DeviceAddressesRequest{Addresses: nonNil(a)}, &out)
	return
}

func (c *Client) UpdateInfo(ctx context.Context) (out model.UpdateView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/update", nil, &out)
	return
}

func (c *Client) UpdateCheck(ctx context.Context) (out model.UpdateView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/update/check", nil, &out)
	return
}

func (c *Client) UpdateSettings(ctx context.Context, req model.UpdateSettingsRequest) (out model.UpdateView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/update/settings", req, &out)
	return
}

func (c *Client) Pause(ctx context.Context, until *time.Time) (out model.PauseView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/pause", model.PauseRequest{Until: until}, &out)
	return
}

func (c *Client) Resume(ctx context.Context) (out model.PauseView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/resume", nil, &out)
	return
}

func (c *Client) GitSettings(ctx context.Context) (out model.GitSettingsView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/device/git-settings", nil, &out)
	return
}

func (c *Client) ApplyGitSettings(ctx context.Context) (out model.GitSettingsView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/device/git-settings", nil, &out)
	return
}

func nonNil[T any](p []T) []T {
	if p == nil {
		return []T{}
	}
	return p
}

func backupPath(ref, suffix string) string { return "/v1/backup/pools/" + url.PathEscape(ref) + suffix }

func (c *Client) BackupInit(ctx context.Context, req model.BackupInitRequest) (out model.BackupInitResult, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/backup/init", req, &out)
	return
}

func (c *Client) BackupEnable(ctx context.Context, ref string) (out model.BackupEnableResult, err error) {
	err = c.call(ctx, http.MethodPost, backupPath(ref, "/enable"), nil, &out)
	return
}

func (c *Client) BackupDisable(ctx context.Context, ref string) error {
	return c.call(ctx, http.MethodPost, backupPath(ref, "/disable"), nil, nil)
}

func (c *Client) BackupSet(ctx context.Context, req model.BackupSetRequest) (out model.BackupSettingsView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/backup/settings", req, &out)
	return
}

func (c *Client) BackupStatus(ctx context.Context, ref string) (out []model.BackupStatusView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/backup/status?"+url.Values{"pool": {ref}}.Encode(), nil, &out)
	return
}

func (c *Client) BackupRun(ctx context.Context, req model.BackupRunRequest) (out model.BackupStatusView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/backup/run", req, &out)
	return
}

func (c *Client) BackupLog(ctx context.Context, ref string, bq model.BackupLogQuery) (out []model.BackupRunView, err error) {
	q := url.Values{"limit": {strconv.Itoa(bq.Limit)}, "failed": {strconv.FormatBool(bq.FailedOnly)}}
	if !bq.Since.IsZero() {
		q.Set("since", bq.Since.UTC().Format(time.RFC3339))
	}
	err = c.call(ctx, http.MethodGet, backupPath(ref, "/log")+"?"+q.Encode(), nil, &out)
	return
}

func (c *Client) BackupEnv(ctx context.Context, ref string) (out model.BackupEnvView, err error) {
	err = c.call(ctx, http.MethodGet, backupPath(ref, "/env"), nil, &out)
	return
}

func (c *Client) BackupReindex(ctx context.Context, ref string) (out model.BackupStatusView, err error) {
	err = c.call(ctx, http.MethodPost, backupPath(ref, "/reindex"), nil, &out)
	return
}

func (c *Client) RemoteSettingsStatus(ctx context.Context) (out model.RemoteSettingsView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/backup/remote-settings", nil, &out)
	return
}

func (c *Client) SetRemoteSettings(ctx context.Context, req model.RemoteSettingsRequest) (out model.RemoteSettingsView, err error) {
	err = c.call(ctx, http.MethodPut, "/v1/backup/remote-settings", req, &out)
	return
}

func (c *Client) NotifyStatus(ctx context.Context) (out model.NotifyStatusView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/notify/status", nil, &out)
	return
}

func (c *Client) NotifyHistory(ctx context.Context, since time.Time) (out []model.AlarmView, err error) {
	path := "/v1/notify/history"
	if !since.IsZero() {
		path += "?" + url.Values{"since": {since.UTC().Format(time.RFC3339Nano)}}.Encode()
	}
	err = c.call(ctx, http.MethodGet, path, nil, &out)
	return
}

func (c *Client) NotifyAck(ctx context.Context, req model.NotifyAckRequest) (out model.NotifyAckResult, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/notify/ack", req, &out)
	return
}

func (c *Client) NotifySet(ctx context.Context, req model.NotifySetRequest) (out model.NotifySetResult, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/notify/settings", req, &out)
	return
}

func (c *Client) NotifyTest(ctx context.Context, channel string) (out []model.ChannelTestResult, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/notify/test", model.NotifyTestRequest{Channel: channel}, &out)
	return
}

func (c *Client) Versions(ctx context.Context, req model.VersionsRequest) (out model.VersionsView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/versions", req, &out)
	out.Files, out.Points, out.Notes = nonNil(out.Files), nonNil(out.Points), nonNil(out.Notes)
	return
}

func (c *Client) States(ctx context.Context, req model.StatesRequest) (out model.StatesView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/explorer/states", req, &out)
	out.States = nonNil(out.States)
	return
}

func (c *Client) Browse(ctx context.Context, req model.BrowseRequest) (out model.BrowseView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/explorer/browse", req, &out)
	out.Entries = nonNil(out.Entries)
	return
}

func (c *Client) PathHistory(ctx context.Context, req model.PathHistoryRequest) (out model.PathHistoryView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/explorer/history", req, &out)
	out.Entries = nonNil(out.Entries)
	return
}

func (c *Client) Restore(ctx context.Context, req model.RestoreRequest) (out model.RestoreSummary, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/restore", req, &out)
	out.Skipped = nonNil(out.Skipped)
	out.SkippedEntries = nonNil(out.SkippedEntries)
	return
}

func (c *Client) RestorePreview(ctx context.Context, req model.RestoreRequest) (out model.RestorePreview, err error) {
	err = c.call(ctx, http.MethodPost, previewPath, req, &out)
	out.Reasons = nonNil(out.Reasons)
	out.RefusedEntries = nonNil(out.RefusedEntries)
	return
}

func (c *Client) RestoreStart(ctx context.Context, req model.RestoreRequest) (model.RestoreJob, error) {
	return c.restoreJob(ctx, http.MethodPost, "/v1/restore/start", req)
}

func (c *Client) RestoreJob(ctx context.Context, pool string) (model.RestoreJob, error) {
	return c.restoreJob(ctx, http.MethodGet, "/v1/restore/job?"+url.Values{"pool": {pool}}.Encode(), nil)
}

func (c *Client) RestoreCancel(ctx context.Context, pool string) (model.RestoreJob, error) {
	return c.restoreJob(ctx, http.MethodPost, "/v1/restore/cancel", model.RestoreCancelRequest{Pool: pool})
}

func (c *Client) restoreJob(ctx context.Context, method, path string, in any) (out model.RestoreJob, err error) {
	err = c.call(ctx, method, path, in, &out)
	out.Request.Paths = nonNil(out.Request.Paths)
	if out.Summary != nil {
		out.Summary.Skipped = nonNil(out.Summary.Skipped)
		out.Summary.SkippedEntries = nonNil(out.Summary.SkippedEntries)
	}
	return
}

func (c *Client) RemoteShow(ctx context.Context) (out model.RemoteView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/remote", nil, &out)
	return
}

func (c *Client) RemoteSet(ctx context.Context, target string) (out model.RemoteView, err error) {
	err = c.call(ctx, http.MethodPut, "/v1/remote", model.RemoteSetRequest{Target: target}, &out)
	return
}

func (c *Client) RemoteClear(ctx context.Context) error {
	return c.call(ctx, http.MethodDelete, "/v1/remote", nil, nil)
}

func (c *Client) HubInfo(ctx context.Context) (out model.HubInfoView, err error) {
	err = c.call(ctx, "GET", "/v1/remote/info", nil, &out)
	return
}

func (c *Client) HubBackupInfo(ctx context.Context) (out model.HubBackupView, err error) {
	err = c.call(ctx, http.MethodGet, "/v1/backup/hub-settings", nil, &out)
	out.Pools = nonNil(out.Pools)
	return
}

func (c *Client) HubBackupSet(ctx context.Context, req model.HubBackupSetRequest) (out model.HubBackupView, err error) {
	err = c.call(ctx, http.MethodPost, "/v1/backup/hub-settings", req, &out)
	out.Pools = nonNil(out.Pools)
	return
}

// RemoteServe copies the daemon's answer to w as it comes; a stream the
// daemon breaks off is an error.
func (c *Client) RemoteServe(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(req); err != nil {
		return err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://blackup/v1/remote/serve?"+url.Values{"device": {device}}.Encode(), &body)
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(hr)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return errorOf(resp)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}
