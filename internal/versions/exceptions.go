package versions

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// A line with "!" in the ignore list shares something below a folder that is
// ignored: "!/a/b" before "/a". Then a folder being ignored says nothing about
// what is below it, and Syncthing's record of each path decides. Only a path
// that such a line can match is asked about, so that a big ignored folder which
// other devices share costs no question for each of its files.

// exceptions are the "!" lines of an ignore list.
type exceptions []exception

// exception is a pattern, one text for each folder level. Matching finds
// everything that Syncthing's own does, and maybe more: what it cannot tell
// (see simple) counts as a match.
type exception struct {
	rooted bool
	levels []string
}

// parseExceptions finds the "!" lines among the patterns of an ignore list.
func parseExceptions(patterns []string) exceptions {
	var out exceptions
	for _, p := range patterns {
		not := false
		for p = strings.TrimSpace(p); ; {
			if rest, ok := strings.CutPrefix(p, "!"); ok && !not {
				p, not = rest, true
			} else if len(p) > 4 && strings.HasPrefix(p, "(?") && p[3] == ')' {
				p = p[4:]
			} else {
				break
			}
		}
		if !not {
			continue
		}
		p, rooted := strings.CutPrefix(fold(p), "/")
		out = append(out, exception{rooted: rooted, levels: strings.Split(strings.TrimSuffix(p, "/"), "/")})
	}
	return out
}

// simple reports whether path.Match reads a level as Syncthing does. "**"
// matches across levels, braces hold alternatives, and a negated class differs:
// it is "[!" there and "[^" here.
func simple(level string) bool {
	return !strings.Contains(level, "**") && !strings.ContainsAny(level, `{}\`) &&
		!strings.Contains(level, "[!") && !strings.Contains(level, "[^")
}

// from compares the levels with those of a path, both from their first one.
// whole reports a match of the path or a folder above it, begins that something
// below the path can match.
func (x exception) from(names []string) (whole, begins bool) {
	for i, level := range x.levels {
		if i == len(names) {
			return false, true
		}
		if !simple(level) {
			return true, true
		}
		if ok, err := path.Match(level, names[i]); !ok && err == nil {
			return false, false
		}
	}
	return true, true
}

// match reports whether a line can match rel or a folder above it (at), and
// something below rel (below).
func (xs exceptions) match(rel string) (at, below bool) {
	names := strings.Split(fold(rel), "/")
	for _, x := range xs {
		if !x.rooted {
			below = true
		}
		for i := range names {
			whole, begins := x.from(names[i:])
			at, below = at || whole, below || begins
			if at && below {
				return true, true
			}
			if x.rooted {
				break
			}
		}
	}
	return at, below
}

// maxBelow is how many questions it may cost to find something shared below one
// ignored folder.
const maxBelow = 1000

// sharedBelow reports whether something below a folder that is ignored belongs
// to the pool all the same, so that the folder is shown. If that is not found
// out with maxBelow questions, it is shown as well: better a folder too many
// than one that is missing.
func (n *nowView) sharedBelow(ctx context.Context, dir string) (bool, error) {
	if _, below := n.c.exceptions.match(dir); !below {
		return false, nil
	}
	if is, ok := n.below[dir]; ok {
		return is, nil
	}
	var paths []string
	full := func() bool { return len(paths) >= maxBelow }
	add := func(rel string) (below bool) {
		at, below := n.c.exceptions.match(rel)
		if at && !full() {
			paths = append(paths, rel)
		}
		return below
	}
	var walk func(nd *node) error
	walk = func(nd *node) error {
		for _, ch := range nd.children {
			if err := ctx.Err(); err != nil || full() {
				return err
			}
			if add(ch.path) {
				if err := walk(ch); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if top := n.c.nodes[dir]; top != nil {
		if err := walk(top); err != nil {
			return false, err
		}
	}
	if n.deleted { // then what was there before shows, too
		if n.old.cat != nil {
			for v := range n.old.cat.Below(dir) {
				if err := ctx.Err(); err != nil {
					return false, err
				}
				if full() {
					break
				}
				if n.c.nodes[v.Path] == nil {
					add(v.Path)
				}
			}
		}
		for _, kept := range n.old.kept {
			for _, k := range keptBelow(kept, dir) {
				if full() {
					break
				}
				if n.c.nodes[k.Path] == nil {
					add(k.Path)
				}
			}
		}
	}
	is := false
	for some := range slices.Chunk(paths, 8*askers) {
		if err := n.s.ask(ctx, n.p.ID, n.c, some); err != nil {
			return false, err
		}
		if is = slices.ContainsFunc(some, func(p string) bool { return n.c.known(p).inPool() }); is {
			break
		}
	}
	if !is && full() {
		n.s.d.Log.Debug("an ignored folder is shown: too much in it to ask about", "pool", n.p.Name, "folder", dir)
		is = true
	}
	n.below[dir] = is
	return is, nil
}

// except judges a row that is ignored, or lies below a folder that is: keep
// says whether it is shown. A folder can be shown only because of what is below
// it; then it is still ignored itself.
func (n *nowView) except(ctx context.Context, r *row, under bool) (keep bool, err error) {
	if len(n.c.exceptions) == 0 {
		return false, nil
	}
	if under && n.c.known(r.Path).inPool() {
		return true, nil
	}
	if r.Kind != model.KindDir && (r.node == nil || r.node.kind != model.KindDir) {
		return false, nil
	}
	r.ignored = true
	return n.sharedBelow(ctx, r.Path)
}
