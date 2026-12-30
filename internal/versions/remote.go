package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/capped"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// Asking a hub (spec §7a.6). This file has the client side (remote.json, the
// restore key, HubCall) and the hub side (ServeVersions, ServeExport) of the
// versions service; internal/remote does the ssh protocol and the checks.

// ErrNoHub: `blackup backup remote set` has not run on this device.
var ErrNoHub = errors.New("no hub is set up on this device (blackup backup remote set <hub>)")

// targetRE is an ssh destination: host, user@host or a config alias. It
// never starts with "-", so ssh cannot take it for an option.
var targetRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:-]{0,252}$`)

var unsafeComment = regexp.MustCompile(`[^A-Za-z0-9._-]`)

type remoteConfig struct {
	Target string `json:"target"`
}

func (s *Service) remotePath() string { return filepath.Join(s.d.RemoteDir, "remote.json") }

// remoteTarget is the hub of remote.json, "" without one (or with one that
// is not a valid target, e.g. edited by hand).
func (s *Service) remoteTarget() string {
	t, _ := s.readTarget()
	return t
}

// readTarget is remoteTarget that tells "no hub" from a remote.json that cannot
// be read (the error).
func (s *Service) readTarget() (string, error) {
	if s.d.RemoteDir == "" {
		return "", nil
	}
	b, err := os.ReadFile(s.remotePath())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var c remoteConfig
	if json.Unmarshal(b, &c) != nil || !targetRE.MatchString(c.Target) {
		return "", nil
	}
	return c.Target, nil
}

// HubCall sends one request to the hub; ErrNoHub without a hub.
func (s *Service) HubCall(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
	t := s.remoteTarget()
	if t == "" || s.d.Dial == nil {
		return ErrNoHub
	}
	return s.d.Dial(t, s.d.KeyFile)(ctx, req, w)
}

// hubListTimeout bounds asking the hub for a list of versions (I3). The
// hub reads its archive index for every request, which takes a few seconds
// for large pools, so the bound is generous; a var for tests.
var hubListTimeout = 120 * time.Second

// errHubSlow is a hub that was reached but did not answer in time.
var errHubSlow = errors.New("the hub did not answer")

// slowHub is the error for a listing that ran into hubListTimeout.
func slowHub() error {
	return fmt.Errorf("%w within %d s", errHubSlow, int(hubListTimeout/time.Second))
}

// askList asks the hub for a list of versions, for hubListTimeout at most.
func (s *Service) askList(ctx context.Context, req model.RemoteRequest) ([]byte, error) {
	buf := capped.New(MaxHubAnswer)
	hctx, cancel := context.WithTimeout(ctx, hubListTimeout)
	defer cancel()
	if err := s.hub(hctx, req, buf); err != nil {
		if ctx.Err() == nil && errors.Is(hctx.Err(), context.DeadlineExceeded) {
			return nil, slowHub() // reached, but too slow: not "not reachable"
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

// hubUnknown is the error of a restore --at that needs the hub's versions
// but could not get them.
func hubUnknown(hubErr error) error {
	const how = "restore a local version explicitly with --version local:… (see blackup pool versions)"
	if errors.Is(hubErr, errHubSlow) {
		return model.Errorf(model.KindConflict, "the hub did not answer within %d s, so hub/backup versions are unknown; %s",
			int(hubListTimeout/time.Second), how)
	}
	if errors.Is(hubErr, model.ErrHubUnreachable) {
		return model.Errorf(model.KindConflict, "the hub is not reachable, so hub/backup versions are unknown; %s (%v)", how, hubErr)
	}
	return model.Errorf(model.KindConflict, "the hub did not list its versions, so hub/backup versions are unknown; %s (%v)", how, hubErr)
}

func defaultKeyGen(ctx context.Context, key, comment string) error {
	out, err := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", key).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ssh-keygen: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *Service) RemoteShow(context.Context) (model.RemoteView, error) {
	v := model.RemoteView{KeyFile: s.d.KeyFile, Device: s.d.Self, Target: s.remoteTarget()}
	v.Configured = v.Target != ""
	if b, err := os.ReadFile(s.d.KeyFile + ".pub"); err == nil {
		v.PublicKey = strings.TrimSpace(string(b))
		v.AuthorizedKeysLine = `command="blackup remote-serve --device ` + s.d.Self + `",restrict ` + v.PublicKey
	}
	return v, nil
}

// RemoteSet makes this device ask target for versions, restores and alarms;
// it creates the restore key if there is none yet.
func (s *Service) RemoteSet(ctx context.Context, target string) (model.RemoteView, error) {
	if !targetRE.MatchString(target) {
		return model.RemoteView{}, model.Errorf(model.KindUsage, "invalid ssh target %q (use host, user@host or an ssh config alias)", target)
	}
	if s.d.RemoteDir == "" || s.d.KeyFile == "" {
		return model.RemoteView{}, model.Errorf(model.KindNotFound, "this device cannot ask a hub")
	}
	if _, err := os.Lstat(s.d.KeyFile); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(s.d.KeyFile), 0o700); err != nil {
			return model.RemoteView{}, err
		}
		gen := s.d.KeyGen
		if gen == nil {
			gen = defaultKeyGen
		}
		name := unsafeComment.ReplaceAllString(s.d.DeviceName, "_")
		if err := gen(ctx, s.d.KeyFile, "blackup-restore@"+name); err != nil {
			return model.RemoteView{}, err
		}
	} else if err != nil {
		return model.RemoteView{}, err
	}
	if err := os.MkdirAll(s.d.RemoteDir, 0o700); err != nil {
		return model.RemoteView{}, err
	}
	if err := os.Chmod(s.d.RemoteDir, 0o700); err != nil {
		return model.RemoteView{}, err
	}
	b, _ := json.Marshal(remoteConfig{Target: target})
	if err := s.changeHub(func() error { return fsutil.WriteFileAtomic(s.remotePath(), append(b, '\n'), 0o600) }); err != nil {
		return model.RemoteView{}, err
	}
	s.d.Log.Info("hub set up for versions and restores", "target", target)
	return s.RemoteShow(ctx)
}

// RemoteClear stops asking the hub; the key stays.
func (s *Service) RemoteClear(context.Context) error {
	if s.d.RemoteDir == "" {
		return nil
	}
	return s.changeHub(func() error {
		if err := os.Remove(s.remotePath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

// SetServe wires the hub side (remote.Server needs the Service itself).
func (s *Service) SetServe(f func(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error) {
	s.serve = f
}

// RemoteServe answers a client on the hub (via the daemon's remote.Server).
func (s *Service) RemoteServe(ctx context.Context, device string, req model.RemoteRequest, w io.Writer) error {
	if s.serve == nil {
		return model.Errorf(model.KindNotFound, "this device does not serve restores")
	}
	return s.serve(ctx, device, req, w)
}

// poolByID is the member pool with exactly this ID: a client names pools by
// ID only, never by name or prefix (a pool named like another's ID must not
// stand in for it after the membership check).
func (s *Service) poolByID(ctx context.Context, id string) (model.BackupPool, error) {
	ps, err := s.backupPools(ctx)
	if err != nil {
		return model.BackupPool{}, err
	}
	for _, p := range ps {
		if p.ID == id && p.Member {
			return p, nil
		}
	}
	return model.BackupPool{}, model.Errorf(model.KindNotFound, "pool %q not found", id)
}

// ServeVersions is Versions as the hub shows it to a client: its own kept
// versions become hub:, the current state is left out (the client has its
// own), and the hub is never asked in turn.
func (s *Service) ServeVersions(ctx context.Context, poolID, rel string) (model.VersionsView, error) {
	p, err := s.poolByID(ctx, poolID)
	if err != nil {
		return model.VersionsView{}, err
	}
	if rel, err = CleanRel(rel); err != nil {
		return model.VersionsView{}, model.WithKind(model.KindUsage, err)
	}
	v, err := s.local(p, rel)
	if err != nil {
		return model.VersionsView{}, err
	}
	files := []model.FileVersion{}
	for _, f := range v.Files {
		switch f.Source {
		case model.SourceCurrent:
			continue
		case model.SourceLocal:
			f.Source, f.ID = model.SourceHub, model.SourceHub+":"+strings.TrimPrefix(f.ID, model.SourceLocal+":")
		}
		files = append(files, f)
	}
	v.Files = files
	v.Points = slices.DeleteFunc(v.Points, func(pt model.FolderPoint) bool { return pt.Source == model.SourceCurrent })
	v.Notes = slices.DeleteFunc(v.Notes, func(n string) bool { return n == noHubNote })
	if v.Kind == model.KindFile && len(v.Files) == 0 {
		v.Kind = model.KindMissing
	}
	return v, nil
}

// ServeExport streams one version of paths as tar to a client: hub:<p> is
// this device's kept version local:<p>, backup:<archive> one of its own
// archives (nil paths: the whole archive). It never asks a hub in turn.
func (s *Service) ServeExport(ctx context.Context, poolID, version string, paths []string, w io.Writer) error {
	p, err := s.poolByID(ctx, poolID)
	if err != nil {
		return err
	}
	switch src, _, _ := strings.Cut(version, ":"); src {
	case model.SourceHub:
		version = model.SourceLocal + ":" + strings.TrimPrefix(version, model.SourceHub+":")
	case model.SourceBackup:
		if !s.hasBackup(p.ID) {
			return model.Errorf(model.KindNotFound, "the hub keeps no backup of this pool")
		}
	default:
		return model.Errorf(model.KindUsage, "only hub: and backup: versions are served")
	}
	rels := paths
	if rels == nil {
		rels = []string{""}
	}
	for _, r := range rels {
		if c, err := CleanRel(r); err != nil || c != r {
			return model.Errorf(model.KindUsage, "invalid path %q", r)
		}
	}
	groups, _, skipped, err := s.plan(ctx, p, rels, model.RestoreRequest{Version: version}, nil)
	if err != nil {
		return err
	}
	if len(groups) != 1 {
		return errors.New("one version per request")
	}
	if len(skipped) > 0 {
		s.d.Log.Info("export leaves paths out", "pool", p.Name, "version", version, "skipped", skipped)
	}
	g := groups[0]
	if g.archive != "" {
		var ps []string
		if !slices.Contains(g.paths, "") {
			ps = g.paths
		}
		return s.d.Backup.Export(ctx, p.ID, g.archive, ps, w)
	}
	root, err := os.OpenRoot(p.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	_, err = writeLocalTar(w, root, g.local)
	return err
}

// MaxHubAnswer bounds what is read of a hub's list of versions, and what a
// hub sends as its catalogue.
const MaxHubAnswer = 64 << 20

// archiveTime reads the time from an archive name of blackup
// ("<pool>-2006-01-02T15:04:05Z").
func archiveTime(name string) (time.Time, bool) {
	const layout = "2006-01-02T15:04:05Z"
	if len(name) < len(layout) {
		return time.Time{}, false
	}
	t, err := time.Parse(layout, name[len(name)-len(layout):])
	return t, err == nil
}
