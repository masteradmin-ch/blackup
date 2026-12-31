package syncthing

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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// API is the subset of the Syncthing REST API blackup uses.
type API interface {
	Ping(ctx context.Context) error
	Version(ctx context.Context) (string, error)
	MyID(ctx context.Context) (string, error)
	SetOptions(ctx context.Context, opts map[string]any) error
	Devices(ctx context.Context) ([]Device, error)
	PutDevice(ctx context.Context, d Device) error
	DeleteDevice(ctx context.Context, id string) error
	Folders(ctx context.Context) ([]Folder, error)
	PutFolder(ctx context.Context, f Folder) error
	DeleteFolder(ctx context.Context, id string) error
	PendingDevices(ctx context.Context) (map[string]PendingDevice, error)
	PendingFolders(ctx context.Context) (map[string]PendingFolder, error)
	DismissPendingDevice(ctx context.Context, id string) error
	DismissPendingFolder(ctx context.Context, folder, device string) error
	Ignores(ctx context.Context, folder string) ([]string, error)
	SetIgnores(ctx context.Context, folder string, lines []string) error
	FolderStatus(ctx context.Context, folder string) (FolderStatus, error)
	FolderErrors(ctx context.Context, folder string) ([]FolderError, error)
	Completion(ctx context.Context, folder, device string) (Completion, error)
	Need(ctx context.Context, folder string, page, perPage int) (NeedPage, error)
	RemoteNeed(ctx context.Context, folder, device string, page, perPage int) ([]NeedFile, error)
	Browse(ctx context.Context, folder string) ([]TreeEntry, error)
	LocalFile(ctx context.Context, folder, file string) (info FileInfo, ok bool, err error)
	Connections(ctx context.Context) (map[string]Connection, error)
	DeviceStats(ctx context.Context) (map[string]DeviceStat, error)
	Events(ctx context.Context, since int, types []string, timeout time.Duration) ([]Event, error)
	Scan(ctx context.Context, folder string) error
	ScanSub(ctx context.Context, folder, sub string) error
}

var _ API = (*Client)(nil)

// DefaultTimeout is the per-request deadline applied when the caller's
// context carries no deadline of its own.
const DefaultTimeout = 30 * time.Second

// eventsMargin is added on top of the caller-requested long-poll timeout so
// the HTTP client's own deadline never expires before Syncthing's
// server-side long poll (the "timeout" query parameter) is due to return.
const eventsMargin = 10 * time.Second

// Client implements API over HTTP.
type Client struct {
	// base is the URL prefix of every request; for a unix-socket client it
	// is only a placeholder host, the transport dials the socket.
	base string
	// apiKey supplies the API key for every request. NewClient wraps a
	// fixed key; NewUnixClient takes a lookup (typically a *Supervisor's
	// APIKey method) so that requests after a crash-restart use the fresh
	// key the supervisor just generated, not a stale one.
	apiKey func() string
	hc     *http.Client
	// timeout is the per-request deadline do() applies when ctx carries none.
	// NewClient sets it to DefaultTimeout; tests may override it directly.
	timeout time.Duration
	// expectID, once set via ExpectDeviceID, is checked against every
	// response's X-Syncthing-Id header.
	expectID atomic.Pointer[string]
	block    block
}

// ErrSuspended is the answer to every request while Syncthing is stopped on
// purpose, because this device is paused or only just resumed.
var ErrSuspended = model.ErrorWithCode(model.KindConflict, model.CodeSyncthingNotReady, "Syncthing is stopping or still starting, try again shortly")

// block is what Block, Unblock and Session share. The zero value is not
// blocked.
type block struct {
	mu     sync.Mutex
	err    error                   // why requests are refused; nil: they are not
	life   context.Context         // until the next Block; nil while blocked or never used
	end    context.CancelCauseFunc // of life
	opened chan struct{}           // closed by Unblock; nil if nobody waits
}

// session returns the current life, or why there is none. The caller holds mu.
func (b *block) session() (context.Context, error) {
	if b.err != nil {
		return nil, b.err
	}
	if b.life == nil {
		b.life, b.end = context.WithCancelCause(context.Background())
	}
	return b.life, nil
}

// Block makes every request fail with err at once, also those under way,
// until Unblock.
func (c *Client) Block(err error) {
	c.block.mu.Lock()
	defer c.block.mu.Unlock()
	c.block.err = err
	if c.block.life != nil {
		c.block.end(err)
		c.block.life, c.block.end = nil, nil
	}
	c.hc.CloseIdleConnections() // they lead to the process that goes away
}

// Unblock lets requests through again.
func (c *Client) Unblock() {
	c.block.mu.Lock()
	defer c.block.mu.Unlock()
	c.block.err = nil
	if c.block.opened != nil {
		close(c.block.opened)
		c.block.opened = nil
	}
}

// Session waits until requests are not blocked and returns a context that
// ends with ctx or at the next Block. Everything asked with it goes to
// Syncthing as started between two blocks, never to a later one.
func (c *Client) Session(ctx context.Context) (context.Context, context.CancelFunc, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		c.block.mu.Lock()
		life, err := c.block.session()
		if err != nil && c.block.opened == nil {
			c.block.opened = make(chan struct{})
		}
		opened := c.block.opened
		c.block.mu.Unlock()
		if err == nil {
			ctx, cancel := bound(ctx, life)
			return ctx, cancel, nil
		}
		select {
		case <-opened:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
}

// bound returns ctx ending with life as well.
func bound(ctx, life context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(life, func() { cancel(context.Cause(life)) })
	return ctx, func() { stop(); cancel(nil) }
}

// NewClient builds a Client for a Syncthing API at baseURL with a fixed key.
func NewClient(baseURL, apiKey string) *Client {
	return &Client{base: strings.TrimRight(baseURL, "/"), apiKey: func() string { return apiKey }, hc: &http.Client{}, timeout: DefaultTimeout}
}

// NewUnixClient builds a Client that talks to Syncthing's GUI/REST API over
// the unix socket at sock (see Supervisor.GUISocket) and looks up the API
// key via apiKey before every single request.
func NewUnixClient(sock string, apiKey func() string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}
	return &Client{base: "http://localhost", apiKey: apiKey, hc: &http.Client{Transport: tr}, timeout: DefaultTimeout}
}

// ExpectDeviceID pins the client to id: every response from here on must
// carry an X-Syncthing-Id header equal to id, or the request fails. Call it
// once id (normally our own device, obtained via the first MyID call and
// checked against the home's certificate) is known.
//
// Defense in depth: the GUI socket sits inside the 0700 Syncthing home, so
// no other user can bind or answer on it. Real Syncthing always sends
// X-Syncthing-Id, so a mismatch (or a missing header) means this response
// did not come from our own instance.
func (c *Client) ExpectDeviceID(id string) { c.expectID.Store(&id) }

// do performs a request with the client's default per-request deadline.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, in, out any) error {
	return c.doDeadline(ctx, c.timeout, method, path, q, in, out)
}

// doDeadline performs a request, applying timeout as the context deadline
// only if ctx does not already carry one.
func (c *Client) doDeadline(ctx context.Context, timeout time.Duration, method, path string, q url.Values, in, out any) error {
	c.block.mu.Lock()
	life, err := c.block.session()
	c.block.mu.Unlock()
	if err != nil {
		return refusedErr(method, path, err)
	}
	ctx, end := bound(ctx, life)
	defer end()
	if _, ok := ctx.Deadline(); !ok && timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if err := c.doRaw(ctx, method, path, q, in, out); err != nil {
		if life.Err() != nil { // whatever it looks like: Syncthing was being stopped
			return refusedErr(method, path, context.Cause(life))
		}
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	return nil
}

// IsNotReady reports whether err says that Syncthing cannot be asked because
// of a pause: ErrSuspended, or why it has not started again. That is no
// failure of the request.
func IsNotReady(err error) bool { return model.CodeOf(err) == model.CodeSyncthingNotReady }

// refusedErr names the request, unless the reason is made for users.
func refusedErr(method, path string, err error) error {
	if IsNotReady(err) {
		return err
	}
	return fmt.Errorf("%s %s: %w", method, path, err)
}

func (c *Client) doRaw(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.apiKey())
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if exp := c.expectID.Load(); exp != nil && *exp != "" {
		if got := resp.Header.Get("X-Syncthing-Id"); got != *exp {
			return fmt.Errorf("response from device %q, want our own %q (a different process may be listening on this socket)", got, *exp)
		}
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return &HTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(b))}
	}
	if out == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func folderQ(folder string) url.Values { return url.Values{"folder": {folder}} }

func (c *Client) Ping(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/rest/system/ping", nil, nil, nil)
}

func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := c.do(ctx, http.MethodGet, "/rest/system/version", nil, nil, &v)
	return v.Version, err
}

func (c *Client) MyID(ctx context.Context) (string, error) {
	var s struct {
		MyID string `json:"myID"`
	}
	err := c.do(ctx, http.MethodGet, "/rest/system/status", nil, nil, &s)
	return s.MyID, err
}

func (c *Client) SetOptions(ctx context.Context, opts map[string]any) error {
	return c.do(ctx, http.MethodPatch, "/rest/config/options", nil, opts, nil)
}

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var out []Device
	err := c.do(ctx, http.MethodGet, "/rest/config/devices", nil, nil, &out)
	return out, err
}

func (c *Client) PutDevice(ctx context.Context, d Device) error {
	return c.do(ctx, http.MethodPut, "/rest/config/devices/"+url.PathEscape(d.DeviceID), nil, d, nil)
}

func (c *Client) DeleteDevice(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/rest/config/devices/"+url.PathEscape(id), nil, nil, nil)
}

func (c *Client) Folders(ctx context.Context) ([]Folder, error) {
	var out []Folder
	err := c.do(ctx, http.MethodGet, "/rest/config/folders", nil, nil, &out)
	return out, err
}

func (c *Client) PutFolder(ctx context.Context, f Folder) error {
	return c.do(ctx, http.MethodPut, "/rest/config/folders/"+url.PathEscape(f.ID), nil, f, nil)
}

func (c *Client) DeleteFolder(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/rest/config/folders/"+url.PathEscape(id), nil, nil, nil)
}

func (c *Client) PendingDevices(ctx context.Context) (map[string]PendingDevice, error) {
	out := map[string]PendingDevice{}
	err := c.do(ctx, http.MethodGet, "/rest/cluster/pending/devices", nil, nil, &out)
	return out, err
}

func (c *Client) PendingFolders(ctx context.Context) (map[string]PendingFolder, error) {
	out := map[string]PendingFolder{}
	err := c.do(ctx, http.MethodGet, "/rest/cluster/pending/folders", nil, nil, &out)
	return out, err
}

func (c *Client) DismissPendingDevice(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/rest/cluster/pending/devices", url.Values{"device": {id}}, nil, nil)
}

// DismissPendingFolder forgets device's offer of folder.
func (c *Client) DismissPendingFolder(ctx context.Context, folder, device string) error {
	return c.do(ctx, http.MethodDelete, "/rest/cluster/pending/folders", url.Values{"folder": {folder}, "device": {device}}, nil, nil)
}

// Ignores returns the folder's ignore patterns. Syncthing answers an unknown
// folder with HTTP 200 and a non-empty "error" field rather than a non-2xx
// status, so that field is checked explicitly.
func (c *Client) Ignores(ctx context.Context, folder string) ([]string, error) {
	var out struct {
		Ignore []string `json:"ignore"`
		Error  string   `json:"error"`
	}
	if err := c.do(ctx, http.MethodGet, "/rest/db/ignores", folderQ(folder), nil, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("GET /rest/db/ignores?folder=%s: %s", folder, out.Error)
	}
	return out.Ignore, nil
}

func (c *Client) SetIgnores(ctx context.Context, folder string, lines []string) error {
	if lines == nil {
		lines = []string{}
	}
	return c.do(ctx, http.MethodPost, "/rest/db/ignores", folderQ(folder), map[string][]string{"ignore": lines}, nil)
}

func (c *Client) FolderStatus(ctx context.Context, folder string) (FolderStatus, error) {
	var out FolderStatus
	err := c.do(ctx, http.MethodGet, "/rest/db/status", folderQ(folder), nil, &out)
	return out, err
}

const errorsPerPage = 1000

// FolderErrors lists what Syncthing could not scan or sync in folder, all pages.
// The list may change between two pages.
func (c *Client) FolderErrors(ctx context.Context, folder string) ([]FolderError, error) {
	all := []FolderError{}
	for page := 1; ; page++ {
		var out struct {
			Errors []FolderError `json:"errors"`
		}
		if err := c.do(ctx, http.MethodGet, "/rest/folder/errors", pageQ(folderQ(folder), page, errorsPerPage), nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Errors...)
		if len(out.Errors) < errorsPerPage {
			return all, nil
		}
	}
}

func (c *Client) Completion(ctx context.Context, folder, device string) (Completion, error) {
	var out Completion
	err := c.do(ctx, http.MethodGet, "/rest/db/completion", url.Values{"folder": {folder}, "device": {device}}, nil, &out)
	return out, err
}

func pageQ(q url.Values, page, perPage int) url.Values {
	q.Set("page", strconv.Itoa(page))
	q.Set("perpage", strconv.Itoa(perPage))
	return q
}

// Need lists what this device still needs of folder, one page (1-based)
// over the concatenation progress, queued, rest (Syncthing's own paging).
func (c *Client) Need(ctx context.Context, folder string, page, perPage int) (NeedPage, error) {
	var out NeedPage
	err := c.do(ctx, http.MethodGet, "/rest/db/need", pageQ(folderQ(folder), page, perPage), nil, &out)
	return out, err
}

// RemoteNeed lists what device still needs of folder, as far as this
// device knows from the device's last index; one page (1-based).
func (c *Client) RemoteNeed(ctx context.Context, folder, device string, page, perPage int) ([]NeedFile, error) {
	var out struct {
		Files []NeedFile `json:"files"`
	}
	q := pageQ(url.Values{"folder": {folder}, "device": {device}}, page, perPage)
	err := c.do(ctx, http.MethodGet, "/rest/db/remoteneed", q, nil, &out)
	return out.Files, err
}

// Browse returns everything that exists in folder according to all devices
// together (Syncthing's global state), as a tree. So it also has what this
// device has not received yet, and what it ignores while another one does not;
// deleted files, and those every device ignores, are left out. Syncthing has no
// tree of a paused folder, and none if a file is shared while a folder above
// it is ignored ("!/a/b" before "/a"): both are errors.
func (c *Client) Browse(ctx context.Context, folder string) ([]TreeEntry, error) {
	var out []TreeEntry
	if err := c.do(ctx, http.MethodGet, "/rest/db/browse", folderQ(folder), nil, &out); err != nil {
		return nil, err
	}
	mapTypes(out)
	return out, nil
}

// LocalFile returns this device's own record of file (relative,
// slash-separated) in folder; ok is false if no device has one. If only others
// have one, ok is true and the info is None.
func (c *Client) LocalFile(ctx context.Context, folder, file string) (FileInfo, bool, error) {
	var out struct {
		Local FileInfo `json:"local"`
	}
	q := folderQ(folder)
	q.Set("file", file)
	err := c.do(ctx, http.MethodGet, "/rest/db/file", q, nil, &out)
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return FileInfo{}, false, nil
	}
	return out.Local, err == nil, err
}

func (c *Client) Connections(ctx context.Context) (map[string]Connection, error) {
	var out struct {
		Connections map[string]Connection `json:"connections"`
	}
	err := c.do(ctx, http.MethodGet, "/rest/system/connections", nil, nil, &out)
	return out.Connections, err
}

func (c *Client) DeviceStats(ctx context.Context) (map[string]DeviceStat, error) {
	out := map[string]DeviceStat{}
	err := c.do(ctx, http.MethodGet, "/rest/stats/device", nil, nil, &out)
	return out, err
}

// Events long-polls for events with ID > since. timeout is Syncthing's
// server-side long-poll duration: it is rounded up to whole seconds (with a
// minimum of 1, so a sub-second value never becomes a non-blocking 0) before
// being sent as the "timeout" query parameter. The client's own request
// deadline is that duration plus eventsMargin, so it does not expire before
// Syncthing's long poll is due to respond.
func (c *Client) Events(ctx context.Context, since int, types []string, timeout time.Duration) ([]Event, error) {
	secs := secondsCeil(timeout)
	q := url.Values{"since": {strconv.Itoa(since)}, "timeout": {strconv.Itoa(secs)}}
	if len(types) > 0 {
		q.Set("events", strings.Join(types, ","))
	}
	var out []Event
	err := c.doDeadline(ctx, time.Duration(secs)*time.Second+eventsMargin, http.MethodGet, "/rest/events", q, nil, &out)
	return out, err
}

// secondsCeil rounds d up to a whole number of seconds, with a minimum of 1.
func secondsCeil(d time.Duration) int {
	s := int((d + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}

func (c *Client) Scan(ctx context.Context, folder string) error {
	return c.do(ctx, http.MethodPost, "/rest/db/scan", folderQ(folder), nil, nil)
}

// ScanSub scans only sub (relative, slash-separated) of folder.
func (c *Client) ScanSub(ctx context.Context, folder, sub string) error {
	q := folderQ(folder)
	q.Set("sub", sub)
	return c.do(ctx, http.MethodPost, "/rest/db/scan", q, nil, nil)
}
