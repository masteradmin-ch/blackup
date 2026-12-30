package versions

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// ErrTooLarge refuses a list of all versions of a pool that is over a limit:
// it is never cut. It reaches a client with its code.
var ErrTooLarge = model.ErrorWithCode(model.KindUsage, model.CodeTooLarge, "the list of this pool's versions is too large")

// maxServedKept bounds the kept versions in one answer: far more than a pool
// has, but little enough to hold and to send. A var for tests.
var maxServedKept = 200_000

// maxServedFolders bounds the folders these lie in. A var for tests.
var maxServedFolders = syncname.MaxFolders

// encodedFor is how long an encoded catalogue stays in memory: after a backup
// all devices ask for the same one. A var for tests.
var encodedFor = 5 * time.Minute

// served is what a hub remembers of its answers, by pool ID. The zero value is
// ready.
type served struct {
	mu   sync.Mutex
	gaps map[string]string // last reason why a list was incomplete

	encoding sync.Mutex // one at a time, it needs much memory
	last     map[string]*encoded
}

type encoded struct {
	revision string
	data     []byte
}

// encode is catalogue.Encode that remembers its last result of a pool for a while.
func (s *served) encode(poolID, revision string, c *catalogue.Catalogue) ([]byte, error) {
	s.encoding.Lock()
	defer s.encoding.Unlock()
	if e := s.last[poolID]; e != nil && e.revision == revision {
		return e.data, nil
	}
	b, err := catalogue.Encode(c)
	if err != nil {
		return nil, err
	}
	if s.last == nil {
		s.last = map[string]*encoded{}
	}
	e := &encoded{revision: revision, data: b}
	s.last[poolID] = e
	time.AfterFunc(encodedFor, func() {
		s.encoding.Lock()
		defer s.encoding.Unlock()
		if s.last[poolID] == e {
			delete(s.last, poolID)
		}
	})
	return b, nil
}

// newGap reports whether gap (nil: none) is there and not the last one of the
// pool: devices ask again and again.
func (s *served) newGap(poolID string, gap error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gap == nil {
		delete(s.gaps, poolID)
		return false
	}
	if s.gaps == nil {
		s.gaps = map[string]string{}
	}
	is := s.gaps[poolID] != gap.Error()
	s.gaps[poolID] = gap.Error()
	return is
}

// ServeCatalogue gives a client the catalogue of this hub's backup, unless
// revision says that the client has it already, and the versions kept here.
// Like ServeVersions it never asks a hub in turn.
func (s *Service) ServeCatalogue(ctx context.Context, poolID, revision string) (model.CatalogueAnswer, error) {
	p, err := s.poolByID(ctx, poolID)
	if err != nil {
		return model.CatalogueAnswer{}, err
	}
	var a model.CatalogueAnswer
	if s.hasBackup(p.ID) {
		c, err := s.d.Backup.Catalogue(p.ID)
		if err != nil {
			return model.CatalogueAnswer{}, err
		}
		a.LeftOut = c.LeftOut > 0
		a.Revision = c.Revision()
		a.Unchanged = a.Revision == revision
		if !a.Unchanged {
			if a.Data, err = s.served.encode(p.ID, a.Revision, c); errors.Is(err, catalogue.ErrTooLarge) {
				return model.CatalogueAnswer{}, ErrTooLarge
			} else if err != nil {
				return model.CatalogueAnswer{}, err
			}
		}
	}
	kept, gap, err := keptUpTo(ctx, p.Path, model.SourceHub, maxServedKept)
	if err != nil {
		return model.CatalogueAnswer{}, err
	}
	if gap == nil {
		gap = folderThere(p)
	}
	if s.served.newGap(p.ID, gap) {
		s.d.Log.Warn("the list of kept versions is incomplete", "pool", p.Name, "err", gap)
	}
	a.Kept, a.KeptIncomplete = kept, gap != nil
	return a, nil
}
