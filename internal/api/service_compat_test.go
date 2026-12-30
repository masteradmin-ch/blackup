package api_test

// Compile-time checks that the real services still implement their api
// interfaces. They live in package api_test (not in internal/pool or
// internal/backup) so that those packages never need to import api.
import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

var (
	_ api.Service       = (*pool.Manager)(nil)
	_ api.BackupService = (*backup.Manager)(nil)
	_ api.NotifyService = (*notify.Service)(nil)
)

var _ api.VersionService = (*versions.Service)(nil)

type onePool struct{ dir string }

func (p onePool) BackupPools(context.Context) ([]model.BackupPool, error) {
	return []model.BackupPool{{ID: "abcd2345abcd2345", Name: "projects", Path: p.dir, Member: true}}, nil
}

// What the explorer refuses reaches the client with its kind and code.
func TestExplorerErrors(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, ".stfolder")
	if err := os.Mkdir(marker, 0o755); err != nil {
		t.Fatal(err)
	}
	vs := versions.NewService(versions.Deps{Pools: onePool{dir}, RemoteDir: t.TempDir()})
	t.Cleanup(vs.Close)
	sock := filepath.Join(t.TempDir(), "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: api.NewServer(api.Services{Pool: struct{ api.Service }{}, Versions: vs}, slog.New(slog.DiscardHandler)).Handler()}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	c, ctx := api.NewClient(sock), context.Background()
	states := func(pool string) error {
		_, err := c.States(ctx, model.StatesRequest{Pool: pool})
		return err
	}
	browse := func(pool, dir, at string) error {
		_, err := c.Browse(ctx, model.BrowseRequest{Pool: pool, Dir: dir, At: at})
		return err
	}
	history := func(pool, path string) error {
		_, err := c.PathHistory(ctx, model.PathHistoryRequest{Pool: pool, Path: path})
		return err
	}
	for _, x := range []struct {
		name string
		err  error
		kind model.ErrorKind
		code string
	}{
		{"states of an unknown pool", states("x"), model.KindNotFound, ""},
		{"browse an unknown pool", browse("x", "", ""), model.KindNotFound, ""},
		{"history in an unknown pool", history("x", "a"), model.KindNotFound, ""},
		{"browse outside", browse("projects", "a/../../b", ""), model.KindUsage, ""},
		{"history outside", history("projects", "../b"), model.KindUsage, ""},
		{"state gone", browse("projects", "", "backup:x"), model.KindNotFound, "state-gone"},
	} {
		if x.err == nil || model.KindOf(x.err) != x.kind || model.CodeOf(x.err) != x.code {
			t.Errorf("%s: %v", x.name, x.err)
		}
	}
	if err := browse("projects", "", ""); err != nil {
		t.Error(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := browse("projects", "", ""); model.KindOf(err) != model.KindConflict || model.CodeOf(err) != "pool_folder_missing" {
		t.Error(err)
	}
}
