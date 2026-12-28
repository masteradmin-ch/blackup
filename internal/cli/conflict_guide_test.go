package cli

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// liveConflicts is a daemon whose list follows what is resolved.
type liveConflicts struct {
	*fake
	view      model.ConflictsView
	identical bool
	// before, if set, runs before the n-th resolve (1-based); its result, if
	// not nil, is the answer.
	before func(n int, req model.ResolveRequest) (*model.ResolveResult, error)
	n      int
	after  func() // if set, runs after every resolve
}

func (l *liveConflicts) Conflicts(context.Context, string) (model.ConflictsView, error) {
	v := l.view
	v.Items = slices.Clone(l.view.Items)
	return v, l.rec("Conflicts")
}

func (l *liveConflicts) ConflictDiff(_ context.Context, _, path string) (model.ConflictDiffView, error) {
	for _, it := range l.view.Items {
		if it.Path == path {
			return model.ConflictDiffView{Item: it, Text: true, Identical: l.identical, Lines: []model.DiffLine{{Op: "+", Text: "new"}}}, l.rec("ConflictDiff:" + path)
		}
	}
	return model.ConflictDiffView{}, model.Errorf(model.KindNotFound, "gone")
}

func (l *liveConflicts) ResolveConflicts(_ context.Context, _ string, req model.ResolveRequest) (model.ResolveResult, error) {
	l.n++
	if l.before != nil {
		if r, err := l.before(l.n, req); r != nil || err != nil {
			return orEmpty(r), err
		}
	}
	var res model.ResolveResult
	for _, want := range req.Items {
		// like the daemon: what is not as expected is left alone
		i := slices.IndexFunc(l.view.Items, func(it model.ConflictItem) bool { return it.Path == want.Path })
		if i < 0 || l.view.Items[i].Copy != want.Expect.Copy || l.view.Items[i].Current != want.Expect.Current {
			res.Items = append(res.Items, model.ResolveItemResult{Path: want.Path, Result: "skipped", Reason: "changed"})
			continue
		}
		taken := l.view.Items[i]
		l.calls = append(l.calls, req.Keep+":"+want.Path)
		l.view.Items = slices.DeleteFunc(l.view.Items, func(it model.ConflictItem) bool { return it.Path == want.Path })
		if req.Keep == "copy" { // the others now compete with another file in use
			for j := range l.view.Items {
				if l.view.Items[j].CurrentPath == taken.CurrentPath {
					l.view.Items[j].Current = taken.Copy
				}
			}
		}
		res.Items = append(res.Items, model.ResolveItemResult{Path: want.Path, Result: "resolved"})
	}
	if l.after != nil {
		l.after()
	}
	return res, nil
}

func orEmpty(r *model.ResolveResult) model.ResolveResult {
	if r == nil {
		return model.ResolveResult{}
	}
	return *r
}

func (l *liveConflicts) resolved() []string {
	return slices.DeleteFunc(slices.Clone(l.calls), func(c string) bool { return !strings.HasPrefix(c, "current:") && !strings.HasPrefix(c, "copy:") })
}

// threeVersions: a.txt with one, b.txt with two other versions.
func threeVersions() *liveConflicts {
	b2 := citem("b.sync-conflict-2.txt", "b.txt", true)
	b2.Copy.MTime = b2.Copy.MTime.Add(10 * time.Minute)
	return &liveConflicts{fake: &fake{}, view: model.ConflictsView{FileCount: 2, KeepVersionsS: 7 * 86400,
		Items: []model.ConflictItem{citem("a.sync-conflict-1.txt", "a.txt", true), citem("b.sync-conflict-1.txt", "b.txt", true), b2}}}
}

func skip(req model.ResolveRequest, reason string) *model.ResolveResult {
	r := &model.ResolveResult{}
	for _, it := range req.Items {
		r.Items = append(r.Items, model.ResolveItemResult{Path: it.Path, Result: "skipped", Reason: reason})
	}
	return r
}

func TestGuide(t *testing.T) {
	for name, tc := range map[string]struct {
		in    string
		setup func(*liveConflicts)
		want  []string // resolved, in order
		out   []string
	}{
		"keep all": {in: "k\nk\n", want: []string{"current:a.sync-conflict-1.txt", "current:b.sync-conflict-2.txt", "current:b.sync-conflict-1.txt"},
			out: []string{"2 files to decide", "can be restored for 7 days", "(1 of 2) a.txt", "[o]ther version (10:30)", "2 files decided, 0 left"}},
		"other of one, second of two": {in: "o\nother\n2\n", want: []string{"copy:a.sync-conflict-1.txt", "copy:b.sync-conflict-1.txt", "current:b.sync-conflict-2.txt"},
			out: []string{"Which one? 1-2:", "1. other version", "2 files decided, 0 left"}},
		"no such number":   {in: "s\no\n7\ns\n", out: []string{"Nothing chosen.", "0 files decided, 2 left"}},
		"differences":      {in: "d\nk\nq\n", want: []string{"current:a.sync-conflict-1.txt"}, out: []string{"+new", "1 file decided, 1 left"}},
		"quit":             {in: "q\n", out: []string{"0 files decided, 2 left"}},
		"end of input":     {in: "", out: []string{"0 files decided, 2 left"}},
		"unknown answer":   {in: "x\n\nq\n", out: []string{"Please answer with one of the letters"}},
		"answer, no enter": {in: "k", want: []string{"current:a.sync-conflict-1.txt"}, out: []string{"1 file decided, 1 left"}},
		"changed meanwhile": {in: "k\nk\nq\n", want: []string{"current:a.sync-conflict-1.txt"}, out: []string{"Not done: it changed in the meantime.", "Done."},
			setup: func(l *liveConflicts) {
				l.before = func(n int, req model.ResolveRequest) (*model.ResolveResult, error) {
					if n == 1 {
						l.view.Items[0].Current.Size = 77
						return skip(req, "changed"), nil
					}
					if n == 2 && req.Items[0].Expect.Current.Size != 77 {
						return nil, errors.New("still sends what it saw first")
					}
					return nil, nil
				}
			}},
		"gone meanwhile": {in: "k\nq\n", out: []string{"no conflict any more", "1 file decided, 1 left"},
			setup: func(l *liveConflicts) {
				l.before = func(_ int, req model.ResolveRequest) (*model.ResolveResult, error) {
					l.view.Items = l.view.Items[1:]
					return skip(req, "not_found"), nil
				}
			}},
		"rest cannot be dropped": {in: "s\no\n1\nq\n", want: []string{"copy:b.sync-conflict-2.txt"},
			out: []string{"Not done: the version you chose is in use, but the others are still there: it changed in the meantime.", "0 files decided, 2 left"},
			setup: func(l *liveConflicts) {
				l.before = func(n int, req model.ResolveRequest) (*model.ResolveResult, error) {
					if n == 2 {
						return skip(req, "changed"), nil
					}
					return nil, nil
				}
			}},
		"a version that came in just now stays": {in: "s\no\n1\n", want: []string{"copy:b.sync-conflict-2.txt", "current:b.sync-conflict-1.txt"},
			setup: func(l *liveConflicts) {
				l.before = func(n int, _ model.ResolveRequest) (*model.ResolveResult, error) {
					if n == 1 {
						l.view.Items = append(l.view.Items, citem("b.sync-conflict-3.txt", "b.txt", true))
					}
					return nil, nil
				}
			}},
		"another version edited after it was shown": {in: "s\no\n1\nq\n", want: []string{"copy:b.sync-conflict-2.txt"},
			out: []string{"the others are still there: it changed in the meantime.", "0 files decided, 2 left"},
			setup: func(l *liveConflicts) {
				l.before = func(int, model.ResolveRequest) (*model.ResolveResult, error) {
					l.view.Items[1].Copy.Size = 4711
					return nil, nil
				}
			}},
		"file deleted right after the choice": {in: "s\no\n1\nq\n", want: []string{"copy:b.sync-conflict-2.txt"},
			out: []string{"the others are still there: it changed in the meantime.", "0 files decided, 2 left"},
			setup: func(l *liveConflicts) {
				l.after = func() {
					for i := range l.view.Items {
						l.view.Items[i].Current = model.ConflictSide{}
					}
				}
			}},
		"not a regular file": {in: "k\nq\n", out: []string{"Not done: it is not a regular file."},
			setup: func(l *liveConflicts) {
				l.before = func(_ int, req model.ResolveRequest) (*model.ResolveResult, error) {
					return skip(req, "not_regular"), nil
				}
			}},
		"identical": {in: "q\n", out: []string{"The versions are identical, keeping the one in use loses nothing."}, setup: func(l *liveConflicts) { l.identical = true }},
		"deleted": {in: "q\n", out: []string{"deleted on one device, changed on another", "[k]eep it deleted", "[o]ther version (2026-11-03 10:30)"},
			setup: func(l *liveConflicts) { l.view.Items[0].Current = model.ConflictSide{} }},
	} {
		t.Run(name, func(t *testing.T) {
			l := threeVersions()
			if tc.setup != nil {
				tc.setup(l)
			}
			code, out, errb := runTTY(t, l, tc.in, true, "pool", "conflicts", "p", "resolve")
			if code != 0 || !slices.Equal(l.resolved(), tc.want) {
				t.Fatalf("code %d resolved %q, want %q\n%s%s", code, l.resolved(), tc.want, out, errb)
			}
			for _, w := range tc.out {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
}

func TestGuideNeedsTerminalAndNoChoice(t *testing.T) {
	for _, tc := range []struct {
		tty  bool
		args []string
	}{{false, nil}, {true, []string{"--keep", "current"}}, {true, []string{"--json"}}, {true, []string{"--yes"}}, {true, []string{"--all"}}, {true, []string{"--keep", "", "--under", ""}}} {
		l := threeVersions()
		code, _, _ := runTTY(t, l, "k\nk\n", tc.tty, append([]string{"pool", "conflicts", "p", "resolve"}, tc.args...)...)
		if code != 2 || l.n != 0 {
			t.Errorf("%+v: code %d, %d requests", tc, code, l.n)
		}
	}
}

func TestGuideStopsOnDaemonError(t *testing.T) {
	l := threeVersions()
	l.before = func(int, model.ResolveRequest) (*model.ResolveResult, error) {
		return nil, errors.New("daemon went away")
	}
	if code, _, errb := runTTY(t, l, "k\nk\n", true, "pool", "conflicts", "p", "resolve"); code != 1 || l.n != 1 || !strings.Contains(errb, "daemon went away") {
		t.Fatalf("code %d, %d requests, %q", code, l.n, errb)
	}
}

// The chosen version is in use already when the daemon goes away: say so.
func TestGuideTellsWhatIsDoneBeforeDaemonError(t *testing.T) {
	l := threeVersions()
	l.before = func(n int, _ model.ResolveRequest) (*model.ResolveResult, error) {
		if n == 2 {
			return nil, api.ErrUnreachable
		}
		return nil, nil
	}
	code, out, _ := runTTY(t, l, "s\no\n1\n", true, "pool", "conflicts", "p", "resolve")
	if code != 3 || !strings.Contains(out, "The version you chose is in use, but the others are still there.") {
		t.Fatalf("code %d out %q", code, out)
	}
}

// Printed commands do what they say when pasted into a shell.
func TestConflictsCommandParses(t *testing.T) {
	const copy = "-my docs/$(x).sync-conflict-1.txt"
	for _, pool := range []string{"p", "-x", "my pool"} {
		for _, c := range []struct{ action, flags, want string }{{"resolve", "--keep current", "current:" + copy}, {"resolve", "--keep copy", "copy:" + copy}, {"show", "", "ConflictDiff:" + copy}} {
			line := conflictsCommand(pool, c.action, c.flags, copy)
			words, err := exec.Command("sh", "-c", `blackup() { printf '%s\0' "$@"; }; `+line).Output()
			if err != nil {
				t.Fatal(err)
			}
			l := &liveConflicts{fake: &fake{}, view: model.ConflictsView{Items: []model.ConflictItem{citem(copy, "x", true)}}}
			args := strings.Split(strings.TrimSuffix(string(words), "\x00"), "\x00")
			if code, _, errb := runTTY(t, l, "", true, args...); code != 0 || !slices.Contains(l.calls, c.want) || !slices.Contains(args, pool) {
				t.Errorf("%s: code %d calls %q err %q", line, code, l.calls, errb)
			}
		}
		if words := conflictsCommand(pool, "resolve", "--all --keep current"); !strings.Contains(words, shellQuote(pool)) {
			t.Error(words)
		}
	}
}

func TestPoolShowCountsConflictFiles(t *testing.T) {
	for _, tc := range []struct {
		files, copies int
		want          string
	}{{2, 5, "Conflicts: 2 files\n"}, {0, 5, "Conflicts: 5 other versions\n"}, {0, 0, "Conflicts: 0 files\n"}} {
		var b strings.Builder
		printDetail(&b, model.PoolDetail{Conflicts: tc.copies, ConflictFiles: tc.files})
		if !strings.Contains(b.String(), tc.want) {
			t.Errorf("want %q in %q", tc.want, b.String())
		}
	}
}

func TestShellQuote(t *testing.T) {
	for _, s := range []string{"a.txt", "a b", "it's", "$(touch x)", "`x`", "-rf", "a\nb", "*", "~", "ä ö", `a\b`, `"q"`, "", "a;b", "!x", "#x", "'"} {
		out, err := exec.Command("sh", "-c", `f() { printf %s "$1"; }; f `+shellQuote(s)).CombinedOutput()
		if err != nil || string(out) != s {
			t.Errorf("%q quoted as %s comes back as %q (%v)", s, shellQuote(s), out, err)
		}
	}
}

func TestConflictListText(t *testing.T) {
	f := &fake{conflicts: model.ConflictsView{FileCount: 4, KeepVersionsS: 86400, Items: []model.ConflictItem{
		citem("my docs/it's.sync-conflict-1.txt", "my docs/it's.txt", true),
		{Path: "r/.git/index.sync-conflict-1", CurrentPath: "r/.git/index", Git: "index", Regular: true, Copy: model.ConflictSide{Exists: true, MTime: t0}, Current: model.ConflictSide{Exists: true, MTime: t0}},
		{Path: "r/.git/HEAD.sync-conflict-1", CurrentPath: "r/.git/HEAD", Git: "internal", Regular: true, Copy: model.ConflictSide{Exists: true, MTime: t0}, Current: model.ConflictSide{Exists: true, MTime: t0}},
		citem("gone.sync-conflict-1.txt", "gone.txt", false),
	}}, git: model.GitSettingsView{Installed: true}}
	_, out, _ := run(t, f, "pool", "conflicts", "p")
	for _, want := range []string{
		"4 files were changed on two devices at the same time.\nBoth versions are still there. Choose which one to use.\n",
		"my docs/it's.txt\n  In use now, from lap  2026-11-03 11:30  2.5 kB\n  Other version         2026-11-03 10:30  1.5 kB\n",
		`blackup pool conflicts p resolve --keep copy -- 'my docs/it'\''s.sync-conflict-1.txt'` + "\n",
		"r/.git/index\n", "Recommended: keep the one in use.", "can hide commits, so there is no recommendation.",
		"deleted on one device, changed on another", "  Leave it deleted:\n", "  Bring back the version of 2026-11-03 10:30:\n",
		"The version you do not use can be restored for 1 day.\n",
		"  blackup pool conflicts p resolve\n", "blackup device git-settings --apply",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(strings.ToLower(out), "conflict cop") || strings.Contains(out, "misleading") {
		t.Errorf("old words in:\n%s", out)
	}
	f.conflicts.KeepVersionsS = 0
	f.git.OK = true
	if _, out, _ = run(t, f, "pool", "conflicts", "p"); !strings.Contains(out, "is kept in .stversions.") || strings.Contains(out, "git-settings") {
		t.Errorf("retention 0, settings right:\n%s", out)
	}
	// a daemon before API level 4 knows neither
	f.conflicts.FileCount = 0
	if _, out, _ = run(t, f, "pool", "conflicts", "p"); strings.Contains(out, "The version you do not use") || !strings.Contains(out, "4 files were") {
		t.Errorf("old daemon:\n%s", out)
	}
}

// A long list stays readable: no commands per file, only those for all.
func TestConflictListManyFiles(t *testing.T) {
	var v model.ConflictsView
	for _, n := range strings.Split("abcdefghijkl", "") {
		v.Items = append(v.Items, citem(n+".sync-conflict-1", n, true))
	}
	_, out, _ := run(t, &fake{conflicts: v}, "pool", "conflicts", "p")
	if strings.Contains(out, "resolve --keep current --") || !strings.Contains(out, "    a.sync-conflict-1\n") || !strings.Contains(out, "resolve --all --keep current") {
		t.Fatalf("out:\n%s", out)
	}
}

func TestResolveAllNamesGitFiles(t *testing.T) {
	v := twoConflicts()
	v.Items[0].Git, v.Items[1].Git = "internal", "index"
	_, _, errb := runTTY(t, &fake{conflicts: v}, "n\n", true, "pool", "conflicts", "p", "resolve", "--keep", "copy", "--all")
	if !strings.Contains(errb, "Use the other version for 2 files (internal Git files among them: 1,") {
		t.Fatalf("prompt %q", errb)
	}
}
