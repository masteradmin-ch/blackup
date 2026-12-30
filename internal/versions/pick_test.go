package versions

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestPickVersion(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }
	file := model.VersionsView{Kind: model.KindFile, Files: []model.FileVersion{
		{ID: "local:copy", Source: model.SourceLocal, Mtime: day(7), Name: "a.sync-conflict-20261007-000000-ABCDEFG.txt"},
		{ID: "local:a", Source: model.SourceLocal, Mtime: day(5)},
		{ID: "backup:p-1", Source: model.SourceBackup, Mtime: day(1)},
	}}
	dir := model.VersionsView{Kind: model.KindDir, Points: []model.FolderPoint{
		{ID: model.SourceCurrent, Source: model.SourceCurrent, Time: day(1)},
		{ID: "backup:p-2", Source: model.SourceBackup, Time: day(5)},
		{ID: "backup:p-1", Source: model.SourceBackup, Time: day(2)},
	}}
	for _, c := range []struct {
		v    model.VersionsView
		at   int
		want string
	}{
		{file, 8, "local:a"}, // a conflict copy was never the file's state
		{file, 4, "backup:p-1"},
		{dir, 5, "backup:p-2"},
		{dir, 4, "backup:p-1"},
		{dir, 1, ""}, // only backups are states of a folder
		{model.VersionsView{Kind: model.KindMissing}, 8, ""},
	} {
		if got, ok := PickVersion(c.v, day(c.at)); got.ID != c.want || ok != (c.want != "") {
			t.Errorf("%s at day %d: %q %v, want %q", c.v.Kind, c.at, got.ID, ok, c.want)
		}
	}
}

// Who resolves --at outside of Restore must learn when Restore would refuse.
func TestVersionsSayWhenAtCannotChoose(t *testing.T) {
	ask := func(s *Service) model.VersionsView {
		t.Helper()
		v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	refused := func(s *Service) string {
		t.Helper()
		at := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
		_, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at})
		if err == nil {
			t.Fatal("restore --at was not refused")
		}
		return err.Error()
	}
	s, _, _ := clientEnv(t, false)
	if got := ask(s).HubUnknown; got != "" {
		t.Errorf("no hub set up: %q", got)
	}
	mustSet(t, s, "docker")
	if got, want := ask(s).HubUnknown, refused(s); got != want {
		t.Errorf("hub down: %q, want %q", got, want)
	}
	s.hub = func(context.Context, model.RemoteRequest, io.Writer) error { return errors.New("hub: not a member") }
	if got, want := ask(s).HubUnknown, refused(s); got != want {
		t.Errorf("hub refuses: %q, want %q", got, want)
	}
	s.hub = func(_ context.Context, _ model.RemoteRequest, w io.Writer) error {
		_, err := io.WriteString(w, "TAR…")
		return err
	}
	if got, want := ask(s).HubUnknown, refused(s); got != want {
		t.Errorf("nonsense: %q, want %q", got, want)
	}
	s, _, _ = clientEnv(t, true)
	mustSet(t, s, "docker")
	if got := ask(s).HubUnknown; got != "" {
		t.Errorf("hub answers: %q", got)
	}
}
