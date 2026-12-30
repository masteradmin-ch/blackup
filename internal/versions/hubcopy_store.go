package versions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/invite"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// Checking what a hub answers, and the files of the copies (see hubcopy.go).

// maxCopyFile bounds what is read of a stored copy. It is more than an answer
// can have, as JSON may be written longer here than the hub wrote it. A var for
// tests.
var maxCopyFile int64 = 2 * MaxHubAnswer

// readAnswer checks a CatalogueAnswer; old is the list whose revision was sent.
// One bad entry makes all of it an errBadAnswer.
func readAnswer(b []byte, old hubList) (hubList, error) {
	bad := func(format string, a ...any) (hubList, error) {
		return hubList{}, fmt.Errorf("%w: %s", errBadAnswer, fmt.Sprintf(format, a...))
	}
	var a struct {
		model.CatalogueAnswer
		Kept json.RawMessage `json:"kept"` // taken apart by readKept
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return bad("%v", err)
	}
	l := hubList{revision: a.Revision, incomplete: a.KeptIncomplete, leftOut: a.LeftOut}
	switch {
	case a.Unchanged:
		if a.Revision == "" || a.Revision != old.revision || len(a.Data) > 0 {
			return bad("unchanged, but not from what this device has")
		}
		l.cat = old.cat
	case a.Revision == "":
		if len(a.Data) > 0 {
			return bad("a catalogue without a revision")
		}
	default:
		c, err := catalogue.Decode(a.Data)
		if err != nil {
			return bad("%v", err)
		}
		if c.Revision() != a.Revision {
			return bad("the catalogue has another revision")
		}
		l.cat = c
	}
	var err error
	if l.kept, err = readKept(a.Kept); errors.Is(err, ErrTooLarge) {
		return hubList{}, err
	} else if err != nil {
		return bad("%v", err)
	}
	return l, nil
}

// readKept reads the versions kept on the hub one by one, so that a senseless
// list is refused before it takes up memory.
func readKept(b []byte) ([]model.KeptVersion, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return nil, errors.New("no list of kept versions")
	}
	out := []model.KeptVersion{}
	for dec.More() {
		if len(out) >= maxServedKept {
			return nil, ErrTooLarge
		}
		var v model.KeptVersion
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		v.Stored, v.Mtime = v.Stored.UTC(), v.Mtime.UTC()
		if err := checkHubKept(v); err != nil {
			return nil, fmt.Errorf("kept version %d: %w", len(out)+1, err)
		}
		out = append(out, v)
	}
	sortKept(out)
	if tooManyFolders(out) {
		return nil, ErrTooLarge
	}
	return out, nil
}

// checkHubKept accepts what keptWalk lists on a hub.
func checkHubKept(v model.KeptVersion) error {
	id, isHub := strings.CutPrefix(v.ID, model.SourceHub+":")
	if !syncname.ValidRel(v.Path) || !syncname.Fits(id) {
		return errors.New("its path is not clean, or too long")
	}
	name, _, ok := hubVersionTarget(id, v.Path)
	if !isHub || !ok {
		return errors.New("its ID is not that of a version of its path")
	}
	if name == v.Path {
		name = ""
	}
	if v.Name != name {
		return errors.New("its name does not fit its ID")
	}
	if v.Size < 0 || !inJSON(v.Stored) || !inJSON(v.Mtime) {
		return errors.New("its size or a time is out of range")
	}
	return nil
}

// copyFile is the file of a copy. It names its hub, so that it never passes for
// the list of another one.
type copyFile struct {
	Hub    string          `json:"hub"`
	Answer json.RawMessage `json:"answer"` // a model.CatalogueAnswer with its data
}

func (s *Service) copyPath(poolID string) (string, error) {
	if s.d.CatalogueDir == "" || !invite.ValidPoolID(poolID) {
		return "", fmt.Errorf("no place for the list of pool %q", poolID)
	}
	return filepath.Join(s.d.CatalogueDir, poolID+copySuffix), nil
}

const copySuffix = ".json"

// readCopy reads the pool's copy if it is target's. It is checked like an
// answer. copies.disk must be held.
func (s *Service) readCopy(poolID, target string) (hubList, error) {
	path, err := s.copyPath(poolID)
	if err != nil {
		return hubList{}, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return hubList{}, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxCopyFile {
		return hubList{}, fmt.Errorf("%s is not a file of a sensible size", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return hubList{}, err
	}
	var f copyFile
	if err := json.Unmarshal(b, &f); err != nil {
		return hubList{}, err
	}
	if f.Hub != target {
		return hubList{}, errors.New("it is from another hub")
	}
	return readAnswer(f.Answer, hubList{})
}

// writeCopy stores l as target's. copies.disk must be held.
func (s *Service) writeCopy(poolID, target string, l hubList) error {
	path, err := s.copyPath(poolID)
	if err != nil {
		return err
	}
	a := model.CatalogueAnswer{Revision: l.revision, Kept: l.kept, KeptIncomplete: l.incomplete, LeftOut: l.leftOut}
	if l.cat != nil {
		if a.Data, err = catalogue.Encode(l.cat); err != nil {
			return err
		}
	}
	answer, err := json.Marshal(a)
	if err != nil {
		return err
	}
	b, err := json.Marshal(copyFile{Hub: target, Answer: answer})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.d.CatalogueDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.d.CatalogueDir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, b, 0o600)
}

// isFrom reports whether the copy at path says that it is target's. It reads
// only the beginning. A file that cannot be read gets the benefit of the doubt.
func isFrom(path, target string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1024)) // a target has 253 characters at most
	if err != nil {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	for _, want := range []json.Token{json.Delim('{'), "hub", target} { // as writeCopy orders it
		if t, err := dec.Token(); err != nil || t != want {
			return false
		}
	}
	return true
}

// removeCopies forgets all copies but those that are from target and of a pool
// in keep, and what an interrupted write left. copies.disk must be held.
func (s *Service) removeCopies(keep map[string]bool, target string) error {
	s.copies.mu.Lock()
	for id, c := range s.copies.pools {
		if !keep[id] || c.target != target {
			delete(s.copies.pools, id)
		}
	}
	s.copies.mu.Unlock()
	es, err := os.ReadDir(s.d.CatalogueDir)
	if s.d.CatalogueDir == "" || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var failed []error
	if err != nil {
		failed = append(failed, err)
	}
	for _, e := range es {
		path := filepath.Join(s.d.CatalogueDir, e.Name())
		id, isCopy := strings.CutSuffix(e.Name(), copySuffix)
		isCopy = isCopy && invite.ValidPoolID(id)
		isTemp := strings.HasPrefix(e.Name(), ".") && strings.Contains(e.Name(), copySuffix+".tmp-") // fsutil.WriteFileAtomic
		if !isTemp && (!isCopy || keep[id] && (!e.Type().IsRegular() || isFrom(path, target))) {
			continue
		}
		if err := os.Remove(path); err != nil {
			failed = append(failed, err)
			continue
		}
		s.copies.mu.Lock()
		if c := s.copies.pools[id]; c != nil {
			c.stored = false // the next answer is written even if nothing changed
		}
		s.copies.mu.Unlock()
	}
	return errors.Join(failed...)
}
