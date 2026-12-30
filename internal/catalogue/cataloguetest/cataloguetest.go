// Package cataloguetest makes archives with file lists for the tests of the
// catalogue and of the packages that use it.
package cataloguetest

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
)

// T0 is the time everything here counts from.
var T0 = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

// Lists are archives (oldest first) with their file lists. An archive without
// an entry in Items has no readable list.
type Lists struct {
	Archives []borg.Archive
	Items    map[string][]borg.Item
}

// Add appends the next archive.
func (l *Lists) Add(items ...borg.Item) borg.Archive {
	a := Archive(len(l.Archives) + 1)
	l.Archives = append(l.Archives, a)
	if l.Items == nil {
		l.Items = map[string][]borg.Item{}
	}
	l.Items[a.Name] = items
	return a
}

// Read gives the list of an archive, for catalogue.Build.
func (l *Lists) Read(name string) ([]borg.Item, error) {
	its, ok := l.Items[name]
	if !ok {
		return nil, errors.New("no list")
	}
	return its, nil
}

// Without is a copy that lacks the archives at the given positions.
func (l *Lists) Without(drop ...int) *Lists {
	out := &Lists{Items: l.Items}
	for i, a := range l.Archives {
		if !slices.Contains(drop, i) {
			out.Archives = append(out.Archives, a)
		}
	}
	return out
}

// Archive is the n-th archive, one hour after the one before.
func Archive(n int) borg.Archive {
	return borg.Archive{Name: fmt.Sprintf("docs-%03d", n), Time: T0.Add(time.Duration(n) * time.Hour)}
}

// File is a file changed so many minutes after T0, with a fraction of a second.
func File(p string, size int64, minute int) borg.Item {
	return borg.Item{Path: p, Type: "-", Size: size, Mtime: T0.Add(time.Duration(minute)*time.Minute + 123456*time.Microsecond)}
}

// Folder is a folder changed so many minutes after T0.
func Folder(p string, minute int) borg.Item {
	return borg.Item{Path: p, Type: "d", Mtime: T0.Add(time.Duration(minute) * time.Minute)}
}

// Link is a symbolic link.
func Link(p, target string) borg.Item {
	return borg.Item{Path: p, Type: "l", Size: int64(len(target)), Mtime: T0, Target: target}
}

// Random plays n steps (one archive each) of life in a pool: files, links and folders come,
// change, go and return with their old content; files become folders and back.
// The names sort around "/" on purpose.
func Random(seed uint64, n int) *Lists {
	rng := rand.New(rand.NewPCG(seed, 169))
	names := []string{"a", "a-b", "a.txt", "a0", "b", "B", "ä", "a\u0308", "x\ny", "bad\xff"}
	l := &Lists{}
	live := map[string]borg.Item{}
	old := map[string][]borg.Item{}
	remove := func(p string) {
		for q, it := range live {
			if q == p || strings.HasPrefix(q, p+"/") {
				old[q] = append(old[q], it)
				delete(live, q)
			}
		}
	}
	for step := range n {
		for range 1 + rng.IntN(12) {
			dir := ""
			for _, p := range slices.Sorted(mapKeys(live)) {
				if live[p].Type == "d" && strings.Count(p, "/") < 3 && rng.IntN(3) == 0 {
					dir = p
				}
			}
			p := path.Join(dir, names[rng.IntN(len(names))])
			was := old[p]
			remove(p)
			switch k := rng.IntN(10); {
			case k < 4:
				live[p] = File(p, int64(rng.IntN(3)), step*60+rng.IntN(60))
			case k < 6:
				live[p] = Folder(p, step)
			case k < 7:
				live[p] = Link(p, names[rng.IntN(len(names))])
			case k < 9 && len(was) > 0:
				live[p] = was[rng.IntN(len(was))]
			}
		}
		items := []borg.Item{{Path: "pipe", Type: "p", Mtime: T0}}
		for _, p := range slices.Sorted(mapKeys(live)) {
			it := live[p]
			if it.Type == "d" {
				it.Mtime = T0.Add(time.Duration(rng.IntN(1000)) * time.Second)
			}
			items = append(items, it)
		}
		rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		l.Add(items...)
	}
	return l
}

func mapKeys(m map[string]borg.Item) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// Reference is a pool like the one measured for the spec: 263 archives, 28 000
// files, 69 000 versions.
func Reference() *Lists {
	const nArchives, nFiles, nVersions = 263, 28_000, 69_000
	rng := rand.New(rand.NewPCG(1, 69))
	words := strings.Fields("report invoice draft photo notes budget archive source test index readme config module letter plan sketch summary old new final")
	word := func() string { return words[rng.IntN(len(words))] }
	stamp := func(n int) time.Time {
		return Archive(n).Time.Add(-time.Duration(rng.IntN(3_600_000_000)) * time.Microsecond)
	}
	var items []borg.Item
	dirs := []string{""}
	for i := range nFiles / 10 {
		d := strings.TrimPrefix(fmt.Sprintf("%s/%s-%d", dirs[rng.IntN(len(dirs))], word(), i), "/")
		dirs = append(dirs, d)
		items = append(items, borg.Item{Path: d, Type: "d", Mtime: T0})
	}
	first := len(items)
	for i := range nFiles {
		p := strings.TrimPrefix(fmt.Sprintf("%s/%s-%s-%d.txt", dirs[rng.IntN(len(dirs))], word(), word(), i), "/")
		items = append(items, borg.Item{Path: p, Type: "-", Size: rng.Int64N(1 << 20), Mtime: stamp(0)})
	}
	l := &Lists{}
	left := nVersions - len(items)
	for n := range nArchives {
		if n > 0 {
			k := left / (nArchives - n)
			left -= k
			items = slices.Clone(items)
			for _, i := range rng.Perm(nFiles)[:k] {
				items[first+i].Size = rng.Int64N(1 << 20)
				items[first+i].Mtime = stamp(n + 1)
			}
		}
		l.Add(items...)
	}
	return l
}
