package versions

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// jobEnv is a device whose backup gives the version of the two files 1.txt and
// 2.txt in two steps.
type jobEnv struct {
	*env
	s     *Service
	other string        // the folder of a second pool
	begun chan struct{} // gets a value when an export begins
	cont  chan error    // lets it write 2.txt; an error breaks it off instead
	deaf  chan struct{} // if set, the end of the restore is ignored until it is closed
}

func newJobEnv(t *testing.T) *jobEnv {
	t.Helper()
	e := &jobEnv{env: newEnv(t), other: newPool(t), begun: make(chan struct{}, 9), cont: make(chan error)}
	e.s = NewService(Deps{Pools: twoPools{e.pool, e.other}, Now: func() time.Time { return e.clock }, Backup: jobArchives{archives{e.fake}, e}})
	t.Cleanup(e.s.Close)
	return e
}

type jobArchives struct {
	archives
	e *jobEnv
}

func (a jobArchives) Export(ctx context.Context, _ string, _ string, _ []string, w io.Writer) error {
	a.e.begun <- struct{}{}
	tw := tar.NewWriter(w)
	file := func(name string) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: 5, ModTime: a.e.clock}); err != nil {
			return err
		}
		_, err := io.WriteString(tw, "new")
		return err
	}
	if err := file("1.txt"); err != nil {
		return err
	}
	io.WriteString(tw, " 1")
	if err := file("2.txt"); err != nil { // the restore has begun to write it
		return err
	}
	if a.e.deaf != nil {
		<-a.e.deaf
		return ctx.Err()
	}
	select {
	case err := <-a.e.cont:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	io.WriteString(tw, " 2")
	return tw.Close()
}

var jobRequest = model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:a2", InPlace: true}

// start starts a job, with a request that is over at once, and waits until
// 1.txt is written.
func (e *jobEnv) start(t *testing.T) model.RestoreJob {
	t.Helper()
	write(t, e.pool, "1.txt", "old 1", e.clock.Add(-time.Hour))
	write(t, e.pool, "2.txt", "old 2", e.clock.Add(-time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	j, err := e.s.RestoreStart(ctx, jobRequest)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	if j.State != model.RestoreRunning || j.ID == "" || j.Pool != "projects" || !j.Started.Equal(e.clock) || j.Finished != nil || j.Summary != nil || j.Request.Version != "backup:a2" {
		t.Fatalf("%+v", j)
	}
	e.until(t, func(j model.RestoreJob) bool { return j.Files == 1 })
	return j
}

func (e *jobEnv) until(t *testing.T, ok func(model.RestoreJob) bool) model.RestoreJob {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		j, err := e.s.RestoreJob(context.Background(), "projects")
		if err != nil {
			t.Fatal(err)
		}
		if ok(j) {
			return j
		}
	}
	t.Fatal("it takes too long")
	return model.RestoreJob{}
}

func ended(j model.RestoreJob) bool { return j.State != model.RestoreRunning }

// contents checks the two files, and that no unfinished one is left.
func (e *jobEnv) contents(t *testing.T, one, two string) {
	t.Helper()
	if a, b := read(t, filepath.Join(e.pool, "1.txt")), read(t, filepath.Join(e.pool, "2.txt")); a != one || b != two {
		t.Errorf("%q %q", a, b)
	}
	if left, _ := filepath.Glob(filepath.Join(e.pool, ".syncthing.*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

func TestJob(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, err error) {
		t.Helper()
		if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeRestoreRunning || err == nil || err.Error() != "a restore of this pool is already running" {
			t.Errorf("%v", err)
		}
	}
	t.Run("outlives its request", func(t *testing.T) {
		e := newJobEnv(t)
		id := e.start(t).ID
		e.cont <- nil
		j := e.until(t, ended)
		if j.State != model.RestoreDone || j.ID != id || j.Files != 2 || j.Summary == nil || j.Summary.Files != 2 || j.Summary.Replaced != 2 || j.Finished == nil || j.Error != "" {
			t.Fatalf("%+v", j)
		}
		e.contents(t, "new 1", "new 2")
		if byID, err := e.s.RestoreJob(ctx, pid); err != nil || byID.ID != id {
			t.Fatal(byID, err)
		}
	})
	t.Run("one in each pool", func(t *testing.T) {
		e := newJobEnv(t)
		first := e.start(t)
		_, err := e.s.RestoreStart(ctx, jobRequest)
		refused(t, err)
		wrong := jobRequest // the first thing to know is that one runs
		wrong.Version = "backup:a9"
		_, err = e.s.RestoreStart(ctx, wrong)
		refused(t, err)
		sum, err := e.s.Restore(ctx, jobRequest)
		refused(t, err)
		if sum.Skipped == nil || sum.SkippedEntries == nil {
			t.Error("no list")
		}
		<-e.begun
		other := jobRequest
		other.Pool = "zzzz2345zzzz2345"
		j, err := e.s.RestoreStart(ctx, other)
		if err != nil || j.ID == first.ID {
			t.Fatal(j, err)
		}
		<-e.begun
		e.cont <- nil
		e.cont <- nil
		e.until(t, ended)
		if j, err := e.s.RestoreJob(ctx, other.Pool); err != nil || j.Pool != pid || j.ID == first.ID {
			t.Fatal(j, err)
		}
	})
	t.Run("a request blocks a job", func(t *testing.T) {
		e := newJobEnv(t)
		done := make(chan error, 1)
		go func() { _, err := e.s.Restore(ctx, jobRequest); done <- err }()
		<-e.begun
		_, err := e.s.RestoreStart(ctx, jobRequest)
		refused(t, err)
		if j, err := e.s.RestoreJob(ctx, "projects"); err != nil || j.State != "" {
			t.Error(j, err)
		}
		e.cont <- nil
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		e.start(t)
	})
	t.Run("cancel", func(t *testing.T) {
		e := newJobEnv(t)
		e.start(t)
		if _, err := e.s.RestoreCancel(ctx, "projects"); err != nil {
			t.Fatal(err)
		}
		j := e.until(t, ended)
		if j.State != model.RestoreCancelled || j.Files != 1 || j.Error != "" || j.Summary == nil || j.Summary.Files != 1 {
			t.Fatalf("%+v", j)
		}
		e.contents(t, "new 1", "old 2")
		if again, err := e.s.RestoreCancel(ctx, pid); err != nil || again.State != model.RestoreCancelled || again.ID != j.ID {
			t.Fatal(again, err)
		}
		if next := e.start(t); next.ID == j.ID { // the place is free again
			t.Fatal("the same ID")
		}
	})
	t.Run("failure", func(t *testing.T) {
		e := newJobEnv(t)
		e.start(t)
		e.cont <- errors.New("borg says \x1b[31mno")
		j := e.until(t, ended)
		if j.State != model.RestoreFailed || !strings.Contains(j.Error, `borg says \x1b[31mno`) || j.Files != 1 {
			t.Fatalf("%+v", j)
		}
		if strings.Contains(j.Error, "already restored") || j.ErrorCode != "" { // the summary has the number
			t.Errorf("%+v", j)
		}
		e.contents(t, "new 1", "old 2")
	})
	t.Run("failure with a code", func(t *testing.T) {
		for err, want := range map[error]string{
			model.ErrorWithCode(model.KindConflict, model.CodeHubUnreachable, "gone"): model.CodeHubUnreachable,
			fmt.Errorf("writing: %w", syscall.ENOSPC):                                 model.CodeDiskFull,
		} {
			e := newJobEnv(t)
			e.start(t)
			e.cont <- err
			if j := e.until(t, ended); j.State != model.RestoreFailed || j.ErrorCode != want || j.Error != err.Error() || j.Summary == nil || j.Summary.Files != 1 {
				t.Errorf("%v: %+v", err, j)
			}
		}
	})
	t.Run("a target without permission", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes everywhere")
		}
		e, folder := newJobEnv(t), t.TempDir()
		t.Cleanup(func() { os.Chmod(folder, 0o700) })
		req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: filepath.Join(folder, "new")}
		os.Chmod(folder, 0) // what is in it cannot be looked at: known before it starts
		for _, f := range []func() error{
			func() error { _, err := e.s.RestorePreview(ctx, req); return err },
			func() error { _, err := e.s.RestoreStart(ctx, req); return err },
		} {
			if err := f(); model.CodeOf(err) != model.CodeNoPermission || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("%v", err)
			}
		}
		os.Chmod(folder, 0o500)
		if _, err := e.s.RestoreStart(ctx, req); err != nil {
			t.Fatal(err)
		}
		if j := e.until(t, ended); j.State != model.RestoreFailed || j.ErrorCode != model.CodeNoPermission || !strings.Contains(j.Error, "permission denied") || j.Summary != nil {
			t.Errorf("%+v", j)
		}
		// The restore folder of blackup is a target like any other.
		e.s.d.RestoreDir, req.To = folder, ""
		if _, err := e.s.Restore(ctx, req); model.CodeOf(err) != model.CodeNoPermission {
			t.Errorf("%v", err)
		}
	})
	t.Run("names the conflict copy", func(t *testing.T) {
		const cpy = "a.sync-conflict-20261008-100000-ABCDEFG"
		for version, want := range map[string]string{"local:" + cpy + "~20261009-110000.txt": cpy + ".txt", "local:a~20261009-110000.txt": ""} {
			e := newJobEnv(t)
			write(t, e.pool, "a.txt", "now", e.clock)
			write(t, e.pool, ".stversions/"+strings.TrimPrefix(version, "local:"), "old", e.clock.Add(-time.Hour))
			j, err := e.s.RestoreStart(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: version, InPlace: true})
			if err != nil || j.Name != want {
				t.Fatalf("%+v %v", j, err)
			}
			if j := e.until(t, ended); j.Name != want || j.State != model.RestoreDone || j.Summary.Files != 1 {
				t.Errorf("%+v", j)
			}
		}
	})
	t.Run("none", func(t *testing.T) {
		e := newJobEnv(t)
		for _, f := range []func(context.Context, string) (model.RestoreJob, error){e.s.RestoreJob, e.s.RestoreCancel} {
			j, err := f(ctx, "projects")
			b, _ := json.Marshal(j)
			if err != nil || j.State != "" || j.Pool != "projects" || strings.Contains(string(b), "null") || strings.Contains(string(b), "0001") {
				t.Errorf("%s %v", b, err)
			}
			if _, err := f(ctx, "nope"); model.KindOf(err) != model.KindNotFound {
				t.Error(err)
			}
		}
	})
}

// A producer that does not end when it should holds up neither the end of the
// daemon nor leaves half a file.
func TestJobEndsWithDaemon(t *testing.T) {
	e := newJobEnv(t)
	e.deaf = make(chan struct{})
	e.start(t)
	begin := time.Now()
	e.s.Close()
	if d := time.Since(begin); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	close(e.deaf)
	j := e.until(t, ended)
	if j.State != model.RestoreCancelled || j.Files != 1 {
		t.Fatalf("%+v", j)
	}
	e.contents(t, "new 1", "old 2")
	if _, err := e.s.RestoreStart(context.Background(), jobRequest); err == nil {
		t.Fatal("started after the end")
	}
	if _, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "local:a~20261009-100000.txt", InPlace: true}); err != nil {
		t.Fatal("the place was not left:", err)
	}
}

// A job does for every kind of version and target what Restore does.
func TestJobEqualsRestore(t *testing.T) {
	ctx := context.Background()
	at := atA2.Add(time.Hour)
	setups := map[string]func(t *testing.T) (*Service, string){
		"own backup": func(t *testing.T) (*Service, string) {
			e := newEnv(t)
			return e.s, e.pool
		},
		"hub": func(t *testing.T) (*Service, string) {
			e := newCopyEnv(t)
			write(t, e.pool.Path, "a.txt", "now", e.now)
			write(t, e.pool.Path, "sub/x", "now", e.now)
			write(t, e.pool.Path, ".stversions/a~20261009-100000.txt", "here", e.now.Add(-time.Hour))
			e.ask(t)
			e.answer = func(ctx context.Context, r model.RemoteRequest, w io.Writer) error {
				switch r.Op {
				case "export":
					return e.hub.s.ServeExport(ctx, r.Pool, r.Version, r.Paths, w)
				case "versions":
					v, err := e.hub.s.ServeVersions(ctx, r.Pool, r.Path)
					if err != nil {
						return err
					}
					return json.NewEncoder(w).Encode(v)
				}
				return e.serve(ctx, r, w)
			}
			return e.s, e.pool.Path
		},
	}
	ran := map[string]int{}
	for setup, prepare := range setups {
		for _, version := range []string{"current", "local:a~20261009-100000.txt", "hub:a~20261009-100000.txt", "backup:a1", "backup:a2", "at"} {
			for _, target := range []string{"to", "in place", "beside"} {
				for _, rel := range []string{"a.txt", "sub", "."} {
					name := strings.Join([]string{setup, version, target, rel}, ", ")
					var results [2]string
					for i := range results {
						s, pool := prepare(t)
						out := filepath.Join(t.TempDir(), "out")
						req := model.RestoreRequest{Pool: "projects", Paths: []string{rel}, Version: version, InPlace: target == "in place", Beside: target == "beside"}
						if target == "to" {
							req.To = out
						}
						if version == "at" {
							req.Version, req.At = "", &at
						}
						var sum model.RestoreSummary
						var err error
						if i == 0 {
							sum, err = s.Restore(ctx, req)
						} else if _, err = s.RestoreStart(ctx, req); err == nil {
							je := jobEnv{s: s}
							j := je.until(t, ended)
							if j.State == model.RestoreFailed {
								err = errors.New(j.Error)
							} else if j.State != model.RestoreDone || j.Summary == nil {
								t.Fatalf("%s: %+v", name, j)
							}
							if j.Summary != nil {
								sum = *j.Summary
							}
						}
						text := "failed"
						if err == nil {
							text = fmt.Sprintf("%+v", sum)
							if i == 0 && sum.Files > 0 {
								src, _, _ := strings.Cut(version, ":")
								ran[setup+", "+src+", "+target]++
							}
						}
						text += fmt.Sprint(snapshot(t, pool))
						if _, serr := os.Stat(out); serr == nil {
							text += fmt.Sprint(snapshot(t, out))
						}
						results[i] = strings.NewReplacer(out, "OUT", pool, "POOL").Replace(text)
						s.Close()
						if err != nil && i == 1 && results[0] != results[1] {
							t.Log(err)
						}
					}
					if results[0] != results[1] {
						t.Errorf("%s:\nrestore %s\njob     %s", name, results[0], results[1])
					}
				}
			}
		}
	}
	for _, src := range []string{"local", "backup", "current", "at"} {
		for setup := range setups {
			for _, target := range []string{"to", "in place", "beside"} {
				usage := src == "current" && target == "in place" || src == "at" && target == "beside"
				if n := ran[setup+", "+src+", "+target]; (n == 0) != usage {
					t.Errorf("%s, %s, %s: %d worked", setup, src, target, n)
				}
			}
		}
	}
	for _, target := range []string{"to", "in place", "beside"} {
		if ran["hub, hub, "+target] == 0 {
			t.Errorf("no kept version of the hub was restored: %s", target)
		}
	}
}

// Whoever watches is told when a job has ended, and can ask for it then.
func TestJobEndIsTold(t *testing.T) {
	e := newJobEnv(t)
	told := make(chan model.RestoreJob, 9)
	e.s.d.JobEnded = func() {
		j, err := e.s.RestoreJob(context.Background(), pid)
		if err != nil {
			t.Error(err)
		}
		told <- j
	}
	e.start(t)
	e.cont <- nil
	if j := <-told; j.State != model.RestoreDone {
		t.Fatalf("%+v", j)
	}
	e.start(t)
	if _, err := e.s.RestoreCancel(context.Background(), pid); err != nil {
		t.Fatal(err)
	}
	if j := <-told; j.State != model.RestoreCancelled || len(told) != 0 {
		t.Fatalf("%+v, told %d more", j, len(told))
	}
}

// What is wrong with a request is said at once, and makes no job.
func TestJobRefused(t *testing.T) {
	e := newJobEnv(t)
	occupied := t.TempDir()
	os.WriteFile(filepath.Join(occupied, "x"), nil, 0o600)
	for name, x := range map[string]struct {
		req  model.RestoreRequest
		kind model.ErrorKind
	}{
		"unknown pool":        {model.RestoreRequest{Pool: "nope", Paths: []string{"a.txt"}, Version: "backup:a2", InPlace: true}, model.KindNotFound},
		"path outside":        {model.RestoreRequest{Paths: []string{"../a"}, Version: "backup:a2", InPlace: true}, model.KindUsage},
		"unknown archive":     {model.RestoreRequest{Paths: []string{"a.txt"}, Version: "backup:a9", InPlace: true}, model.KindNotFound},
		"unknown version":     {model.RestoreRequest{Paths: []string{"a.txt"}, Version: "local:a~20200101-000000.txt", InPlace: true}, model.KindNotFound},
		"nonsense version":    {model.RestoreRequest{Paths: []string{"a.txt"}, Version: "x", InPlace: true}, model.KindUsage},
		"not in the archive":  {model.RestoreRequest{Paths: []string{"never"}, Version: "backup:a2", InPlace: true}, model.KindNotFound},
		"whole pool beside":   {model.RestoreRequest{Paths: []string{"."}, Version: "backup:a2", Beside: true}, model.KindUsage},
		"two targets":         {model.RestoreRequest{Paths: []string{"a.txt"}, Version: "backup:a2", Beside: true, InPlace: true}, model.KindUsage},
		"target inside":       {model.RestoreRequest{Paths: []string{"a.txt"}, Version: "backup:a2", To: filepath.Join(e.pool, "x")}, model.KindUsage},
		"target not empty":    {model.RestoreRequest{Paths: []string{"a.txt"}, Version: "backup:a2", To: occupied}, model.KindUsage},
		"neither at nor what": {model.RestoreRequest{Paths: []string{"a.txt"}}, model.KindUsage},
	} {
		if x.req.Pool == "" {
			x.req.Pool = "projects"
		}
		if _, err := e.s.RestoreStart(context.Background(), x.req); err == nil || model.KindOf(err) != x.kind {
			t.Errorf("%s: %v", name, err)
		}
	}
	if j, err := e.s.RestoreJob(context.Background(), "projects"); err != nil || j.State != "" {
		t.Fatal(j, err)
	}
	e.start(t) // nothing holds the place
}

// The list tells that the hub has no such version, but is never asked for.
func TestJobRefusedByList(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a9", InPlace: true}
	e.ask(t)
	n := e.count()
	if _, err := e.s.RestoreStart(ctx, req); model.CodeOf(err) != model.CodeStateGone || e.count() != n {
		t.Fatal(err)
	}
	req.Paths = []string{"never"}
	req.Version = "backup:a2"
	e.answer = func(ctx context.Context, r model.RemoteRequest, w io.Writer) error {
		return e.hub.s.ServeExport(ctx, r.Pool, r.Version, r.Paths, w)
	}
	if _, err := e.s.RestoreStart(ctx, req); err != nil { // only the hub knows
		t.Fatal(err)
	}
	for {
		if j, _ := e.s.RestoreJob(ctx, "projects"); j.State == model.RestoreFailed && strings.Contains(j.Error, "never is not in backup:a2") && j.Summary == nil {
			break
		} else if j.State != model.RestoreRunning {
			t.Fatalf("%+v", j)
		}
		time.Sleep(time.Millisecond)
	}
}

// Many ask, start and cancel at once (for the race detector).
func TestJobConcurrent(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(e.s.Close)
	ctx := context.Background()
	req := model.RestoreRequest{Pool: pid, Paths: []string{"a.txt"}, Version: "backup:a1", InPlace: true}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 30 {
				var err error
				switch i % 4 {
				case 0:
					_, err = e.s.RestoreStart(ctx, req)
				case 1:
					_, err = e.s.Restore(ctx, req)
				case 2:
					_, err = e.s.RestoreCancel(ctx, pid)
				default:
					var j model.RestoreJob
					j, err = e.s.RestoreJob(ctx, pid)
					json.Marshal(j)
				}
				if err != nil && model.KindOf(err) != model.KindConflict {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}

// noPool is for a server that is asked about restores only. Handler takes these
// two methods before any request.
type noPool struct{ api.Service }

func (noPool) OpenPool(context.Context, string) error  { return nil }
func (noPool) ClosePool(context.Context, string) error { return nil }

// The window tells a refused second start by its code, through the API.
func TestAPIRestoreRunningCode(t *testing.T) {
	e := newJobEnv(t)
	srv := httptest.NewServer(api.NewServer(api.Services{Pool: noPool{}, Versions: e.s}, slog.New(slog.DiscardHandler)).Handler())
	defer srv.Close()
	e.start(t)
	body, err := json.Marshal(jobRequest)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/restore/start", "/v1/restore"} {
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var got model.Error
		err = json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		if err != nil || got.Code != "restore_running" || got.Kind != model.KindConflict || got.Message != "a restore of this pool is already running" {
			t.Errorf("%s: %d %+v %v", path, resp.StatusCode, got, err)
		}
	}
	e.cont <- nil
	e.until(t, ended)
}
