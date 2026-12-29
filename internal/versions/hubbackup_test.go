package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func hubBackupEnv(t *testing.T, answer func(req model.RemoteRequest, w io.Writer) error) (*Service, *[]model.RemoteRequest) {
	t.Helper()
	var calls []model.RemoteRequest
	s := NewService(Deps{Pools: pools{t.TempDir()}, RemoteDir: filepath.Join(t.TempDir(), "remote")})
	s.hub = func(_ context.Context, req model.RemoteRequest, w io.Writer) error {
		calls = append(calls, req)
		return answer(req, w)
	}
	return s, &calls
}

func TestHubBackupInfoAsksTheHub(t *testing.T) {
	s, calls := hubBackupEnv(t, func(_ model.RemoteRequest, w io.Writer) error {
		return json.NewEncoder(w).Encode(model.HubBackupView{RemoteSettings: model.RemoteSettingsView{Allowed: true},
			Pools: []model.HubBackupPool{{PoolID: pid, Pool: "projects", Enabled: true}}})
	})
	v, err := s.HubBackupInfo(context.Background())
	if err != nil || !v.RemoteSettings.Allowed || len(v.Pools) != 1 || (*calls)[0].Op != "backup-info" {
		t.Fatalf("%+v %v %+v", v, err, *calls)
	}
}

type poolList []model.BackupPool

func (p poolList) BackupPools(context.Context) ([]model.BackupPool, error) { return p, nil }

func TestPoolExactIDWinsOverName(t *testing.T) {
	const other = "bcdefgh234567777"
	s := NewService(Deps{Pools: poolList{{ID: other, Name: pid, Member: true}, {ID: pid, Name: "docs", Member: true}}, RemoteDir: t.TempDir()})
	if p, err := s.pool(context.Background(), pid); err != nil || p.Name != "docs" {
		t.Fatalf("%+v %v", p, err)
	}
}

// The hub's answer is not trusted: a pool without a usable ID, or listed
// twice, is left out (the window keys its rows by it).
func TestHubBackupDropsOddAndRepeatedPools(t *testing.T) {
	const other = "bcdefgh234567777"
	s, _ := hubBackupEnv(t, func(_ model.RemoteRequest, w io.Writer) error {
		return json.NewEncoder(w).Encode(model.HubBackupView{Pools: []model.HubBackupPool{
			{PoolID: pid, Pool: "projects"}, {PoolID: "", Pool: "none"}, {PoolID: "../x", Pool: "odd"}, {PoolID: pid, Pool: "again"}, {PoolID: other, Pool: "docs"}}})
	})
	check := func(v model.HubBackupView, err error) {
		t.Helper()
		if err != nil || len(v.Pools) != 2 || v.Pools[0].Pool != "projects" || v.Pools[1].PoolID != other {
			t.Fatalf("%+v %v", v, err)
		}
	}
	check(s.HubBackupInfo(context.Background()))
	n := 14
	check(s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: pid, Patch: model.BackupSettingsPatch{KeepDaily: &n}}))
}

func TestHubBackupSetResolvesThePoolAndSendsThePatch(t *testing.T) {
	s, calls := hubBackupEnv(t, func(_ model.RemoteRequest, w io.Writer) error {
		return json.NewEncoder(w).Encode(model.HubBackupView{Pools: []model.HubBackupPool{}})
	})
	n := 14
	for _, ref := range []string{"projects", pid, pid[:4]} {
		if _, err := s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: ref, Patch: model.BackupSettingsPatch{KeepDaily: &n}}); err != nil {
			t.Fatal(ref, err)
		}
	}
	for _, c := range *calls {
		if c.Op != "backup-set" || c.Pool != pid || c.Patch == nil || *c.Patch.KeepDaily != 14 {
			t.Fatalf("%+v", c)
		}
	}
	if _, err := s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: "nope", Patch: model.BackupSettingsPatch{KeepDaily: &n}}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: "projects"}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

// Phase-4 spec §4.3 rule 5 and §8.2: an older hub refuses the unknown
// operation (backup-info) or the unknown field (patch on backup-set).
func TestHubBackupOlderHubIsUnsupported(t *testing.T) {
	refusal := func(msg string) func(model.RemoteRequest, io.Writer) error {
		return func(model.RemoteRequest, io.Writer) error { return model.Errorf(model.KindUsage, "hub: %s", msg) }
	}
	s, _ := hubBackupEnv(t, refusal(`operation "backup-info" is not allowed`))
	if _, err := s.HubBackupInfo(context.Background()); model.CodeOf(err) != model.CodeHubUnsupported || model.KindOf(err) != model.KindConflict {
		t.Fatalf("%v", err)
	}
	n := 9
	s, _ = hubBackupEnv(t, refusal(`malformed request: json: unknown field "patch"`))
	if _, err := s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: "projects", Patch: model.BackupSettingsPatch{KeepDaily: &n}}); model.CodeOf(err) != model.CodeHubUnsupported {
		t.Fatalf("%v", err)
	}
	// other refusals and the denied code pass through unchanged
	s, _ = hubBackupEnv(t, func(model.RemoteRequest, io.Writer) error {
		return model.ErrorWithCode(model.KindUsage, model.CodeRemoteSettingsDenied, "hub: the backup settings can only be changed on the hub")
	})
	if _, err := s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: "projects", Patch: model.BackupSettingsPatch{KeepDaily: &n}}); model.CodeOf(err) != model.CodeRemoteSettingsDenied {
		t.Fatalf("%v", err)
	}
	s, _ = hubBackupEnv(t, refusal("this device is not a member of that pool"))
	if _, err := s.HubBackupInfo(context.Background()); model.CodeOf(err) != "" || model.KindOf(err) != model.KindUsage {
		t.Fatalf("%v", err)
	}
}

func TestHubBackupWithoutHubOrUnreachable(t *testing.T) {
	s, _ := hubBackupEnv(t, func(model.RemoteRequest, io.Writer) error { return ErrNoHub })
	if _, err := s.HubBackupInfo(context.Background()); model.KindOf(err) != model.KindNotFound || !errors.Is(err, ErrNoHub) {
		t.Fatalf("%v", err)
	}
	// P4-83b: a hub that cannot be asked, or answers something unreadable,
	// is "not possible right now" (conflict) with a code clients react to,
	// not an internal error.
	s, _ = hubBackupEnv(t, func(model.RemoteRequest, io.Writer) error {
		return fmt.Errorf("%w: timed out", model.ErrHubUnreachable)
	})
	_, err := s.HubBackupInfo(context.Background())
	if !errors.Is(err, model.ErrHubUnreachable) || model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeHubUnreachable ||
		err.Error() != "hub not reachable: timed out" {
		t.Fatalf("%v kind=%s code=%q", err, model.KindOf(err), model.CodeOf(err))
	}
	n := 9
	_, err = s.HubBackupSet(context.Background(), model.HubBackupSetRequest{PoolID: "projects", Patch: model.BackupSettingsPatch{KeepDaily: &n}})
	if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeHubUnreachable {
		t.Fatalf("set: %v", err)
	}
	s, _ = hubBackupEnv(t, func(_ model.RemoteRequest, w io.Writer) error { _, err := io.WriteString(w, "<html>"); return err })
	_, err = s.HubBackupInfo(context.Background())
	if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeHubUnreachable || !strings.HasPrefix(err.Error(), "the hub answered nonsense: ") {
		t.Fatalf("nonsense: %v kind=%s code=%q", err, model.KindOf(err), model.CodeOf(err))
	}
}

// P4-83c: askHub bounds the whole question by hubBackupTimeout; a hub that
// stalls is given up on (internal/remote turns the deadline into
// ErrHubUnreachable, as the fake does here).
func TestHubBackupStallingHubTimesOut(t *testing.T) {
	old := hubBackupTimeout
	hubBackupTimeout = 50 * time.Millisecond
	t.Cleanup(func() { hubBackupTimeout = old })
	s, _ := hubBackupEnv(t, func(model.RemoteRequest, io.Writer) error { return nil })
	s.hub = func(ctx context.Context, _ model.RemoteRequest, _ io.Writer) error {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: no answer in time (%w)", model.ErrHubUnreachable, ctx.Err())
		case <-time.After(10 * time.Second):
			return errors.New("no deadline on the hub's context")
		}
	}
	start := time.Now()
	_, err := s.HubBackupInfo(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) || model.CodeOf(err) != model.CodeHubUnreachable || time.Since(start) > 5*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
}
