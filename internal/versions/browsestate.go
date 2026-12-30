package versions

import (
	"context"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// browseState answers for a past state, from the lists alone.
func (s *Service) browseState(ctx context.Context, p model.BackupPool, l listing, dir string, pick picker, req model.BrowseRequest) (model.BrowseView, error) {
	st, ok := findState(l.cat, req.At)
	if !ok {
		return model.BrowseView{}, model.ErrorWithCode(model.KindNotFound, model.CodeStateGone, "the state %q does not exist (any more)", req.At)
	}
	old := newPast(l)
	old.before, old.until = st.Seq, st.Time
	if l.info.Origin == model.OriginOwn && req.Deleted && folderThere(p) == nil { // what is kept here says when something was deleted
		c, err := s.content(ctx, p)
		if err != nil {
			return model.BrowseView{}, err
		}
		old.addLocal(c.kept, l.info)
	}

	var v model.BrowseView
	var rows []row
	there := map[string]bool{}
	for ver := range l.cat.At(st.Seq, dir) {
		if err := ctx.Err(); err != nil {
			return model.BrowseView{}, err
		}
		if ver.Type == "-" {
			v.Files++
			v.Bytes += ver.Size
		}
		if key, ok := pick.key(ver.Path); ok {
			there[ver.Path] = true
			r := newRow(ver.Path, key, versionKind(ver))
			r.Status, r.Mtime, r.Size = model.StatusHere, ver.Mtime, ver.Size
			rows = append(rows, r)
		}
	}
	if req.Deleted {
		for rel, vs := range byPath(l.cat.Below(dir)) {
			if err := ctx.Err(); err != nil {
				return model.BrowseView{}, err
			}
			if there[rel] {
				continue
			}
			key, ok := pick.key(rel)
			if !ok {
				continue
			}
			// Without a trace it came after this state.
			if t, ok := old.trace(rel, vs); ok && t.last.Seq != 0 {
				r := newRow(rel, key, t.kind)
				r.Status, r.trace = model.StatusDeleted, t
				rows = append(rows, r)
			}
		}
	}
	sortRows(rows)
	if pick.deep {
		rows, v.More = cut(rows, 0, searchHits)
		v.Total = len(rows)
	} else {
		v.Total = len(rows)
		rows, v.More = cut(rows, req.Offset, folderPage)
	}
	for i := range rows {
		r := &rows[i]
		switch {
		case r.Status == model.StatusDeleted:
			old.describe(r)
		case r.Kind == model.KindDir:
			r.Files = old.filesIn(r.Path, trace{last: st})
		}
	}
	v.Entries = entries(rows)
	return v, nil
}

// findState finds a state whose contents are known by its ID.
func findState(c *catalogue.Catalogue, id string) (catalogue.State, bool) {
	if c == nil {
		return catalogue.State{}, false
	}
	for _, st := range c.States {
		if !st.Unknown && stateID(st) == id {
			return st, true
		}
	}
	return catalogue.State{}, false
}
