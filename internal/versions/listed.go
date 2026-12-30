package versions

import (
	"context"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// What the lists on this device tell about a version that only the hub has, for
// those who do not ask the hub itself.

const noListText = "there is no list of the hub's versions on this device yet"

// listed is lookup that takes the hub's versions from the list on this device.
func (s *Service) listed(ctx context.Context, p model.BackupPool, rel string) (model.VersionsView, error, error) {
	v, err := s.local(p, rel)
	if err != nil || s.hasBackup(p.ID) || s.remoteTarget() == "" {
		return v, nil, err
	}
	l, err := s.lists(ctx, p, false)
	if err != nil {
		return v, nil, err
	}
	files, points, dir := []model.FileVersion{}, []model.FolderPoint{}, false
	if l.cat != nil {
		files, points, dir, _ = FromCatalogue(l.cat, rel) // what it does not know is not on offer
	}
	for _, k := range l.hub {
		f := model.FileVersion{ID: k.ID, Source: model.SourceHub, Mtime: k.Mtime, Size: k.Size, Replaced: k.Stored, Name: k.Name}
		if k.Name == rel { // rel is the conflict copy itself
			f.Name = ""
		} else if k.Path != rel {
			continue
		}
		files = append(files, f)
	}
	addHubVersions(&v, dir, files, points)
	return v, noList(l), nil
}

// listedFirst is listed, but asks the hub if there is no list here that could
// know rel (none yet, or the hub is older).
func (s *Service) listedFirst(ctx context.Context, p model.BackupPool, rel string) (model.VersionsView, error, error) {
	v, hubErr, err := s.listed(ctx, p, rel)
	if err == nil && hubErr != nil && v.Kind == model.KindMissing {
		return s.lookup(ctx, p, rel)
	}
	return v, hubErr, err
}

// noList is the reason why there is no list of the hub's versions, nil if there
// is one.
func noList(l listing) error {
	if l.cat != nil {
		return nil
	}
	switch l.info.Problem {
	case "":
		if l.info.Reachable { // it has no backup of the pool
			return nil
		}
		return model.Errorf(model.KindConflict, noListText)
	case model.ListHubOld:
		return model.ErrorWithCode(model.KindConflict, model.CodeHubUnsupported, "the hub runs an older blackup and does not tell what its versions contain; update blackup on the hub")
	case model.ListUnreachable, model.ListSlow:
		return model.ErrorWithCode(model.KindConflict, model.CodeHubUnreachable, noListText+", and the hub does not answer")
	}
	return model.Errorf(model.KindConflict, noListText)
}

// contentsUnknown is why itemsOf has no answer for a group.
func contentsUnknown(l listing, g group) error {
	version := g.version()
	switch {
	case len(g.local) > 0:
		return model.Errorf(model.KindConflict, "%s cannot be read on this device now", g.label)
	case strings.HasPrefix(version, model.SourceBackup+":") && l.cat != nil && hasState(l.cat, version):
		return model.Errorf(model.KindConflict, "what %s contains is not known; its list of files is missing", version)
	}
	if err := noList(l); err != nil {
		return err
	}
	return unknownVersion(version)
}

// hasState reports whether the catalogue has the archive of a version ID, though
// maybe not its contents.
func hasState(c *catalogue.Catalogue, version string) bool {
	_, ok := c.State(strings.TrimPrefix(version, model.SourceBackup+":"))
	return ok
}

func unknownVersion(version string) error {
	if strings.HasPrefix(version, model.SourceBackup+":") {
		return model.ErrorWithCode(model.KindNotFound, model.CodeStateGone, "the state %q does not exist (any more)", version)
	}
	return model.Errorf(model.KindNotFound, "version %s not found (see blackup pool versions)", version)
}
