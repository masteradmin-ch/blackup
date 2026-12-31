package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

var ErrDaemonRunning = errors.New("another blackup daemon is already running for this BLACKUP_HOME")

// Listen opens the unix socket with mode 0600. A live socket means another
// daemon runs; a dead leftover socket file is replaced.
func Listen(socket string) (net.Listener, error) {
	if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		c.Close()
		return nil, ErrDaemonRunning
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return nil, err
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// The socket file gets its mode at bind time: a umask of 0o177 makes it
	// 0600 at once, so it never carries the process's ambient umask and no
	// path-based chmod (which would follow a swapped-in symlink) is needed.
	// The daemon is still single-threaded here, so this cannot race another
	// goroutine's file creation. Umask is always restored, even on error.
	old := syscall.Umask(0o177)
	ln, err := net.Listen("unix", socket)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	return ln, nil
}

// Server turns a Service into an http.Handler. The daemon builds its own
// http.Server around Handler() (so it can share one server/listener with the
// startingGate); Server itself does not serve, keeping exactly one place
// that owns the listener's lifecycle.
type Server struct {
	svc Services
	log *slog.Logger
}

func NewServer(s Services, log *slog.Logger) *Server {
	return &Server{svc: s, log: log}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	ref := func(r *http.Request) string { return r.PathValue("ref") }
	mux.Handle("GET /v1/status", s.h(func(r *http.Request) (any, error) {
		v, err := s.svc.Pool.Status(r.Context())
		v.APILevel = model.APILevel
		return v, err
	}))
	mux.HandleFunc("GET /v1/watch", s.watch)
	mux.Handle("GET /v1/pools", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.ListPools(r.Context()) }))
	mux.Handle("POST /v1/pools", s.h(func(r *http.Request) (any, error) {
		var req model.CreatePoolRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Pool.CreatePool(r.Context(), req.Name, req.Path, req.Software)
	}))
	mux.Handle("POST /v1/join", s.h(func(r *http.Request) (any, error) {
		var req model.JoinRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Pool.JoinPool(r.Context(), req.Code, req.Path, req.Name)
	}))
	mux.Handle("GET /v1/pools/{ref}", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.ShowPool(r.Context(), ref(r)) }))
	mux.Handle("GET /v1/pools/{ref}/invite", s.h(func(r *http.Request) (any, error) {
		code, err := s.svc.Pool.Invite(r.Context(), ref(r))
		return model.InviteView{Code: code}, err
	}))
	mux.Handle("POST /v1/pools/{ref}/leave", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.LeavePool(r.Context(), ref(r)) }))
	for action, fn := range map[string]func(context.Context, string) error{
		"open": s.svc.Pool.OpenPool, "close": s.svc.Pool.ClosePool,
	} {
		mux.Handle("POST /v1/pools/{ref}/"+action, s.h(func(r *http.Request) (any, error) { return empty{}, fn(r.Context(), ref(r)) }))
	}
	mux.Handle("POST /v1/pools/{ref}/remove", s.h(func(r *http.Request) (any, error) {
		var req model.RemoveMemberRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return empty{}, s.svc.Pool.RemoveMember(r.Context(), ref(r), req.Device)
	}))
	mux.Handle("GET /v1/pools/{ref}/ignores", s.h(func(r *http.Request) (any, error) {
		p, err := s.svc.Pool.Ignores(r.Context(), ref(r))
		return model.IgnorePatterns{Patterns: p}, err
	}))
	for route, fn := range map[string]func(context.Context, string, []string) ([]string, error){
		"PUT /v1/pools/{ref}/ignores":         s.svc.Pool.SetIgnores,
		"POST /v1/pools/{ref}/ignores/add":    s.svc.Pool.AddIgnores,
		"POST /v1/pools/{ref}/ignores/remove": s.svc.Pool.RemoveIgnores,
	} {
		mux.Handle(route, s.h(func(r *http.Request) (any, error) {
			var req model.IgnorePatterns
			if err := decode(r, &req); err != nil {
				return nil, err
			}
			p, err := fn(r.Context(), ref(r), req.Patterns)
			return model.IgnorePatterns{Patterns: p}, err
		}))
	}
	mux.Handle("POST /v1/pools/{ref}/settings", s.h(func(r *http.Request) (any, error) {
		var p model.PoolSettingsPatch
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		return s.svc.Pool.SetPoolSettings(r.Context(), ref(r), p)
	}))
	mux.Handle("GET /v1/pools/{ref}/conflicts", s.h(func(r *http.Request) (any, error) {
		return s.svc.Pool.Conflicts(r.Context(), ref(r))
	}))
	mux.Handle("GET /v1/pools/{ref}/conflicts/diff", s.h(func(r *http.Request) (any, error) {
		path := r.URL.Query().Get("path")
		if path == "" {
			return nil, model.Errorf(model.KindUsage, "path is required")
		}
		return s.svc.Pool.ConflictDiff(r.Context(), ref(r), path)
	}))
	// A partly skipped resolve is still HTTP 200: the per-item results must
	// reach the caller (spec §12).
	mux.Handle("POST /v1/pools/{ref}/conflicts/resolve", s.h(func(r *http.Request) (any, error) {
		var req model.ResolveRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Pool.ResolveConflicts(r.Context(), ref(r), req)
	}))
	mux.Handle("GET /v1/pools/{ref}/pending", s.h(func(r *http.Request) (any, error) {
		limit, err := queryInt(r, "limit")
		if err != nil {
			return nil, err
		}
		return s.svc.Pool.Pending(r.Context(), ref(r), r.URL.Query().Get("device"), limit)
	}))
	mux.Handle("GET /v1/pools/{ref}/history", s.h(func(r *http.Request) (any, error) {
		q, err := historyQuery(r)
		if err != nil {
			return nil, err
		}
		return s.svc.Pool.History(r.Context(), ref(r), q)
	}))
	mux.Handle("GET /v1/stats", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.Stats(r.Context()) }))
	mux.Handle("GET /v1/pools/{ref}/stats", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.PoolStats(r.Context(), ref(r)) }))
	mux.Handle("GET /v1/pools/{ref}/events", s.h(func(r *http.Request) (any, error) {
		limit, err := queryInt(r, "limit")
		if err != nil {
			return nil, err
		}
		return s.svc.Pool.PoolEvents(r.Context(), ref(r), limit)
	}))
	mux.Handle("PUT /v1/device/name", s.h(func(r *http.Request) (any, error) {
		var req model.DeviceNameRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return empty{}, s.svc.Pool.SetDeviceName(r.Context(), req.Name)
	}))
	mux.Handle("GET /v1/device/addresses", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.DeviceAddresses(r.Context()) }))
	mux.Handle("PUT /v1/device/addresses", s.h(func(r *http.Request) (any, error) {
		var req model.DeviceAddressesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Pool.SetDeviceAddresses(r.Context(), req.Addresses)
	}))
	mux.Handle("GET /v1/device/git-settings", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.GitSettings(r.Context()) }))
	mux.Handle("POST /v1/device/git-settings", s.h(func(r *http.Request) (any, error) { return s.svc.Pool.ApplyGitSettings(r.Context()) }))
	s.backupRoutes(mux, ref)
	s.notifyRoutes(mux)
	s.versionRoutes(mux)
	s.updateRoutes(mux)
	s.pauseRoutes(mux)
	return mux
}

// backupRoutes serves BackupService (Phase-3 spec §7.1–§7.6); without one
// every route answers "not available".
func (s *Server) backupRoutes(mux *http.ServeMux, ref func(*http.Request) string) {
	bk := func(fn func(r *http.Request) (any, error)) http.Handler {
		return s.h(func(r *http.Request) (any, error) {
			if err := need(s.svc.Backup, "backup"); err != nil {
				return nil, err
			}
			return fn(r)
		})
	}
	mux.Handle("POST /v1/backup/init", bk(func(r *http.Request) (any, error) {
		var req model.BackupInitRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Backup.BackupInit(r.Context(), req)
	}))
	mux.Handle("POST /v1/backup/pools/{ref}/enable", bk(func(r *http.Request) (any, error) { return s.svc.Backup.BackupEnable(r.Context(), ref(r)) }))
	mux.Handle("POST /v1/backup/pools/{ref}/disable", bk(func(r *http.Request) (any, error) {
		return empty{}, s.svc.Backup.BackupDisable(r.Context(), ref(r))
	}))
	mux.Handle("POST /v1/backup/settings", bk(func(r *http.Request) (any, error) {
		var req model.BackupSetRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Backup.BackupSet(r.Context(), req)
	}))
	mux.Handle("GET /v1/backup/status", bk(func(r *http.Request) (any, error) {
		return s.svc.Backup.BackupStatus(r.Context(), r.URL.Query().Get("pool"))
	}))
	mux.Handle("POST /v1/backup/run", bk(func(r *http.Request) (any, error) {
		var req model.BackupRunRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Backup.BackupRun(r.Context(), req)
	}))
	mux.Handle("GET /v1/backup/pools/{ref}/log", bk(func(r *http.Request) (any, error) {
		q := model.BackupLogQuery{FailedOnly: r.URL.Query().Get("failed") == "true"}
		var err error
		if q.Limit, err = queryInt(r, "limit"); err != nil {
			return nil, err
		}
		if v := r.URL.Query().Get("since"); v != "" {
			if q.Since, err = time.Parse(time.RFC3339, v); err != nil {
				return nil, model.Errorf(model.KindUsage, "invalid since %q", v)
			}
		}
		return s.svc.Backup.BackupLog(r.Context(), ref(r), q)
	}))
	mux.Handle("GET /v1/backup/pools/{ref}/env", bk(func(r *http.Request) (any, error) { return s.svc.Backup.BackupEnv(r.Context(), ref(r)) }))
	mux.Handle("POST /v1/backup/pools/{ref}/reindex", bk(func(r *http.Request) (any, error) {
		return s.svc.Backup.BackupReindex(r.Context(), ref(r))
	}))
	mux.Handle("GET /v1/backup/remote-settings", bk(func(r *http.Request) (any, error) {
		return s.svc.Backup.RemoteSettingsStatus(r.Context())
	}))
	mux.Handle("PUT /v1/backup/remote-settings", bk(func(r *http.Request) (any, error) {
		var req model.RemoteSettingsRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Backup.SetRemoteSettings(r.Context(), req)
	}))
}

// notifyRoutes serves NotifyService (Phase-3 spec §6.4, §7.7); without one
// every route answers "not available".
func (s *Server) notifyRoutes(mux *http.ServeMux) {
	nt := func(fn func(r *http.Request) (any, error)) http.Handler {
		return s.h(func(r *http.Request) (any, error) {
			if err := need(s.svc.Notify, "notifications"); err != nil {
				return nil, err
			}
			return fn(r)
		})
	}
	mux.Handle("GET /v1/notify/status", nt(func(r *http.Request) (any, error) { return s.svc.Notify.NotifyStatus(r.Context()) }))
	mux.Handle("GET /v1/notify/history", nt(func(r *http.Request) (any, error) {
		var since time.Time
		if v := r.URL.Query().Get("since"); v != "" {
			var err error
			if since, err = time.Parse(time.RFC3339, v); err != nil {
				return nil, model.Errorf(model.KindUsage, "invalid since %q", v)
			}
		}
		return s.svc.Notify.NotifyHistory(r.Context(), since)
	}))
	mux.Handle("POST /v1/notify/ack", nt(func(r *http.Request) (any, error) {
		var req model.NotifyAckRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Notify.NotifyAck(r.Context(), req)
	}))
	mux.Handle("POST /v1/notify/settings", nt(func(r *http.Request) (any, error) {
		var req model.NotifySetRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Notify.NotifySet(r.Context(), req)
	}))
	mux.Handle("POST /v1/notify/test", nt(func(r *http.Request) (any, error) {
		var req model.NotifyTestRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Notify.NotifyTest(r.Context(), req.Channel)
	}))
}

// versionRoutes serves VersionService (Phase-3 spec §7a.4, §7a.5); without
// one every route answers "not available".
func (s *Server) versionRoutes(mux *http.ServeMux) {
	vs := func(fn func(r *http.Request) (any, error)) http.Handler {
		return s.h(func(r *http.Request) (any, error) {
			if err := need(s.svc.Versions, "versions"); err != nil {
				return nil, err
			}
			return fn(r)
		})
	}
	mux.Handle("POST /v1/versions", vs(func(r *http.Request) (any, error) {
		var req model.VersionsRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.Versions(r.Context(), req)
	}))
	mux.Handle("POST /v1/restore", vs(func(r *http.Request) (any, error) {
		var req model.RestoreRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.Restore(r.Context(), req)
	}))
	mux.Handle("POST "+previewPath, vs(func(r *http.Request) (any, error) {
		var req model.RestoreRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.RestorePreview(r.Context(), req)
	}))
	mux.Handle("POST /v1/restore/start", vs(func(r *http.Request) (any, error) {
		var req model.RestoreRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.RestoreStart(r.Context(), req)
	}))
	mux.Handle("GET /v1/restore/job", vs(func(r *http.Request) (any, error) {
		return s.svc.Versions.RestoreJob(r.Context(), r.URL.Query().Get("pool"))
	}))
	mux.Handle("POST /v1/restore/cancel", vs(func(r *http.Request) (any, error) {
		var req model.RestoreCancelRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.RestoreCancel(r.Context(), req.Pool)
	}))
	mux.Handle("POST "+explorerPath+"states", vs(func(r *http.Request) (any, error) {
		var req model.StatesRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.States(r.Context(), req)
	}))
	mux.Handle("POST "+explorerPath+"browse", vs(func(r *http.Request) (any, error) {
		var req model.BrowseRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.Browse(r.Context(), req)
	}))
	mux.Handle("POST "+explorerPath+"history", vs(func(r *http.Request) (any, error) {
		var req model.PathHistoryRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.PathHistory(r.Context(), req)
	}))
	mux.Handle("GET /v1/remote", vs(func(r *http.Request) (any, error) { return s.svc.Versions.RemoteShow(r.Context()) }))
	mux.Handle("GET /v1/remote/info", vs(func(r *http.Request) (any, error) { return s.svc.Versions.HubInfo(r.Context()) }))
	mux.Handle("PUT /v1/remote", vs(func(r *http.Request) (any, error) {
		var req model.RemoteSetRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.RemoteSet(r.Context(), req.Target)
	}))
	mux.Handle("DELETE /v1/remote", vs(func(r *http.Request) (any, error) { return empty{}, s.svc.Versions.RemoteClear(r.Context()) }))
	mux.Handle("GET /v1/backup/hub-settings", vs(func(r *http.Request) (any, error) { return s.svc.Versions.HubBackupInfo(r.Context()) }))
	mux.Handle("POST /v1/backup/hub-settings", vs(func(r *http.Request) (any, error) {
		var req model.HubBackupSetRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Versions.HubBackupSet(r.Context(), req)
	}))
	// The answer is a raw stream; an error before its first byte is a JSON
	// error as usual, one after it cuts the stream, so the client sees a
	// broken tar and never a short one that looks complete.
	mux.HandleFunc("POST /v1/remote/serve", func(w http.ResponseWriter, r *http.Request) {
		if err := need(s.svc.Versions, "versions"); err != nil {
			s.writeErr(w, r, err)
			return
		}
		var req model.RemoteRequest
		if err := decode(r, &req); err != nil {
			s.writeErr(w, r, err)
			return
		}
		sw := &startWriter{w: w, rc: http.NewResponseController(w), log: s.log}
		ctx := r.Context()
		if req.Op == "catalogue" {
			sw.until = time.Now().Add(remoteList)
			var cancel context.CancelFunc
			ctx, cancel = context.WithDeadline(ctx, sw.until)
			defer cancel()
		}
		err := s.svc.Versions.RemoteServe(ctx, r.URL.Query().Get("device"), req, sw)
		switch {
		case err != nil && !sw.started:
			s.writeErr(w, r, err)
		case err != nil:
			s.log.Warn("remote request failed mid-stream", "op", req.Op, "err", err)
			panic(http.ErrAbortHandler)
		case !sw.started:
			sw.start() // an empty answer
		}
		_ = sw.rc.Flush()
		if sw.guarded {
			sw.deadline(time.Time{})
		}
	})
}

// remoteStall is how long one write of a remote answer may make no
// progress: a client that stops reading must not hold the hub's export
// (and its borg slot) forever (I3).
var remoteStall = 2 * time.Minute

// remoteList is how long the answer to catalogue may take in all: a client that
// reads slowly must not hold one of the few places for listings. Its own limit is
// 2 min (versions.hubListTimeout).
var remoteList = 3 * time.Minute

// startWriter sends the 200 header with the first byte, so that an error
// before any output can still become a JSON error response. Every
// remoteChunk must be written within remoteStall.
type startWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	log     *slog.Logger
	started bool
	guarded bool // a write deadline was set
	warned  bool
	until   time.Time // the end of the whole answer; zero: none
}

// deadline sets the write deadline; if that is not possible (a wrapped
// ResponseWriter), the stall guard is missing, which is logged once.
func (s *startWriter) deadline(t time.Time) {
	if err := s.rc.SetWriteDeadline(t); err != nil {
		if !s.warned {
			s.warned = true
			s.log.Warn("remote answer without stall guard: cannot set a write deadline", "err", err)
		}
		return
	}
	s.guarded = true
}

func (s *startWriter) start() {
	s.w.Header().Set("Content-Type", "application/octet-stream")
	s.w.WriteHeader(http.StatusOK)
	s.started = true
}

// remoteChunk is how much must get through within remoteStall: a large answer
// written at once may take longer as a whole.
const remoteChunk = 256 << 10

func (s *startWriter) Write(p []byte) (int, error) {
	if !s.started {
		s.start()
	}
	written := 0
	for chunk := range slices.Chunk(p, remoteChunk) {
		stall := time.Now().Add(remoteStall)
		if !s.until.IsZero() && s.until.Before(stall) {
			stall = s.until
		}
		s.deadline(stall)
		n, err := s.w.Write(chunk)
		written += n
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

// noteHeader carries the request's notes (model.AddNote), each one
// URL-escaped, so any text fits into a header.
const noteHeader = "Blackup-Note"

func (s *Server) updateRoutes(mux *http.ServeMux) {
	up := func(fn func(*http.Request) (any, error)) http.Handler {
		return s.h(func(r *http.Request) (any, error) {
			if err := need(s.svc.Update, "updates"); err != nil {
				return nil, err
			}
			return fn(r)
		})
	}
	mux.Handle("GET /v1/update", up(func(r *http.Request) (any, error) { return s.svc.Update.UpdateInfo(r.Context()) }))
	mux.Handle("POST /v1/update/check", up(func(r *http.Request) (any, error) { return s.svc.Update.UpdateCheck(r.Context()) }))
	mux.Handle("POST /v1/update/settings", up(func(r *http.Request) (any, error) {
		var req model.UpdateSettingsRequest
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return s.svc.Update.UpdateSettings(r.Context(), req)
	}))
}

func (s *Server) pauseRoutes(mux *http.ServeMux) {
	ps := func(fn func(*http.Request) (any, error)) http.Handler {
		return s.h(func(r *http.Request) (any, error) {
			if err := need(s.svc.Pause, "pause"); err != nil {
				return nil, err
			}
			return fn(r)
		})
	}
	mux.Handle("POST /v1/pause", ps(func(r *http.Request) (any, error) {
		var req model.PauseRequest
		// no body at all: without end
		if err := decode(r, &req); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return s.svc.Pause.Pause(r.Context(), req.Until)
	}))
	mux.Handle("POST /v1/resume", ps(func(r *http.Request) (any, error) { return s.svc.Pause.Resume(r.Context()) }))
}

// explorerPath starts the paths of the explorer, whose requests change nothing
// though they are POST (a path in a pool does not fit into every URL). The same
// goes for previewPath.
const (
	explorerPath = "/v1/explorer/"
	previewPath  = "/v1/restore/preview"
)

// onlyReads reports whether a request changes nothing, so that the watchers need
// not be told.
func onlyReads(r *http.Request) bool {
	return r.Method == http.MethodGet || strings.HasPrefix(r.URL.Path, explorerPath) || r.URL.Path == previewPath
}

// h adapts a handler function to JSON responses and typed errors; the
// notes the handler adds become response headers.
func (s *Server) h(fn func(*http.Request) (any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, notes := model.WithNotes(r.Context())
		out, err := fn(r.WithContext(ctx))
		for _, n := range notes.List() {
			w.Header().Add(noteHeader, url.QueryEscape(n))
		}
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		if !onlyReads(r) && s.svc.OnChange != nil {
			s.svc.OnChange()
		}
		writeJSON(w, http.StatusOK, out)
	})
}

// maxBody is the largest request body the daemon reads.
const maxBody = 1 << 20

// errTooLarge answers a body over maxBody (413, kind usage).
var errTooLarge = model.Errorf(model.KindUsage, "request too large (over 1 MiB)")

func decode(r *http.Request, v any) error {
	// No ResponseWriter: the 413 comes from writeErr (errTooLarge).
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return errTooLarge
		}
		return model.WithKind(model.KindUsage, fmt.Errorf("invalid request: %w", err))
	}
	return nil
}

// queryInt reads an optional integer query parameter (missing = 0).
func queryInt(r *http.Request, key string) (int, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, model.Errorf(model.KindUsage, "invalid %s %q", key, v)
	}
	return n, nil
}

// historyQuery reads the history filter from the query string; since is an
// RFC 3339 time (fractional seconds allowed).
func historyQuery(r *http.Request) (model.HistoryQuery, error) {
	v := r.URL.Query()
	q := model.HistoryQuery{Device: v.Get("device"), Path: v.Get("path")}
	var err error
	if q.Limit, err = queryInt(r, "limit"); err != nil {
		return q, err
	}
	if s := v.Get("since"); s != "" {
		if q.Since, err = time.Parse(time.RFC3339, s); err != nil {
			return q, model.Errorf(model.KindUsage, "invalid since %q", s)
		}
	}
	return q, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

var statusOf = map[model.ErrorKind]int{
	model.KindUsage:    http.StatusBadRequest,
	model.KindNotFound: http.StatusNotFound,
	model.KindConflict: http.StatusConflict,
	model.KindInternal: http.StatusInternalServerError,
}

func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	kind := model.KindOf(err)
	if kind == model.KindInternal {
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	status := statusOf[kind]
	if errors.Is(err, errTooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	writeJSON(w, status, model.Error{Kind: kind, Message: fmt.Sprint(err), Code: model.CodeOf(err)})
}

// need reports an optional service that this daemon does not run.
func need(svc any, name string) error {
	if svc == nil {
		return model.Errorf(model.KindNotFound, "%s is not available on this device", name)
	}
	return nil
}
