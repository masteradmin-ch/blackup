package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

var t0 = time.Date(2026, 11, 3, 10, 30, 0, 0, time.Local)

func citem(copy, cur string, curExists bool) model.ConflictItem {
	return model.ConflictItem{Path: copy, CurrentPath: cur, Origin: "misleading", InUseBy: "lap", Regular: true,
		Copy:    model.ConflictSide{Exists: true, Size: 1500, MTime: t0},
		Current: model.ConflictSide{Exists: curExists, Size: 2500, MTime: t0.Add(time.Hour)}}
}

// runIn runs the CLI with stdin text and a terminal flag.
func runTTY(t *testing.T, svc api.Full, stdin string, tty bool, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	a := &App{Stdout: &out, Stderr: &errb, Stdin: strings.NewReader(stdin), IsTerminal: func() bool { return tty },
		Connect:   func() (api.Full, error) { return svc, nil },
		RunDaemon: func(context.Context) error { return nil }, Editor: func(string) error { return nil }}
	code := a.Run(args)
	return code, out.String(), errb.String()
}

func twoConflicts() model.ConflictsView {
	return model.ConflictsView{Items: []model.ConflictItem{
		citem("github/a.sync-conflict-1.txt", "github/a.txt", true),
		citem("docs/b.sync-conflict-1.txt", "docs/b.txt", false),
	}}
}

func TestConflictsListTable(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	code, out, _ := run(t, f, "pool", "conflicts", "p")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"2 files were changed on two devices", "github/a.txt\n", "In use now, from lap", "Other version", "1.5 kB", "2.5 kB", "deleted on one device, changed on another"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "misleading") || strings.Contains(out, "ORIGIN") {
		t.Errorf("the list names the copy's origin: %q", out)
	}
}

func TestConflictsListEmptyAndJSON(t *testing.T) {
	_, out, _ := run(t, &fake{}, "pool", "conflicts", "p")
	if !strings.Contains(out, "No conflicts.") {
		t.Fatalf("out %q", out)
	}
	_, out, _ = run(t, &fake{}, "--json", "pool", "conflicts", "p")
	if !strings.Contains(out, `"items": []`) || !strings.Contains(out, `"files": []`) {
		t.Fatalf("json %q", out)
	}
}

func TestConflictsShowText(t *testing.T) {
	f := &fake{diff: model.ConflictDiffView{Item: citem("a.sync-conflict-1.txt", "a.txt", true), Text: true,
		Lines: []model.DiffLine{{Op: "@", Text: "@@ -1,2 +1,2 @@"}, {Op: " ", Text: "same"}, {Op: "-", Text: "old"}, {Op: "+", Text: "new\x1b[31m"}}}}
	code, out, _ := run(t, f, "pool", "conflicts", "p", "show", "a.sync-conflict-1.txt")
	if code != 0 || f.calls[len(f.calls)-1] != "ConflictDiff:a.sync-conflict-1.txt" {
		t.Fatalf("code %d calls %v", code, f.calls)
	}
	for _, want := range []string{"Other version: a.sync-conflict-1.txt (1.5 kB, changed 2026-11-03 10:30)\n", "In use now:    a.txt (2.5 kB, changed 2026-11-03 11:30, from lap)\n", "@@ -1,2 +1,2 @@\n", " same\n", "-old\n", "+new\\x1b[31m\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("raw escape in output %q", out)
	}
}

func TestConflictsShowBinaryAndMissingCurrent(t *testing.T) {
	f := &fake{diff: model.ConflictDiffView{Item: citem("a.sync-conflict-1.bin", "a.bin", false)}}
	_, out, _ := run(t, f, "pool", "conflicts", "p", "show", "a.sync-conflict-1.bin")
	if !strings.Contains(out, "not a text file") || !strings.Contains(out, "deleted") {
		t.Fatalf("out %q", out)
	}
	f.diff.TooLarge = true
	if _, out, _ = run(t, f, "pool", "conflicts", "p", "show", "a.sync-conflict-1.bin"); !strings.Contains(out, "too large to show the differences (over 1 MiB or 50000 lines)") {
		t.Fatalf("too large: out %q", out)
	}
	if code, _, _ := run(t, f, "pool", "conflicts", "p", "show"); code != 2 {
		t.Fatalf("show without copy: code %d", code)
	}
}

func TestResolveOneCopy(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	code, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "github/a.sync-conflict-1.txt", "--keep", "current")
	if code != 0 {
		t.Fatalf("code %d out %q", code, out)
	}
	if len(f.resolveReqs) != 1 || f.resolveReqs[0].Keep != "current" || len(f.resolveReqs[0].Items) != 1 {
		t.Fatalf("reqs %+v", f.resolveReqs)
	}
	it := f.resolveReqs[0].Items[0]
	if it.Expect.Copy.Size != 1500 || it.Expect.Current.Size != 2500 || !it.Expect.Current.Exists {
		t.Fatalf("expect %+v", it.Expect)
	}
	if !strings.Contains(out, "resolved  github/a.sync-conflict-1.txt\n") || !strings.Contains(out, "1 resolved, 0 skipped") {
		t.Fatalf("out %q", out)
	}
}

func TestResolveUsageErrors(t *testing.T) {
	cases := [][]string{
		{"resolve", "x", "--all"},                               // keep missing
		{"resolve", "x", "--keep", "both"},                      // keep wrong
		{"resolve", "--keep", "current"},                        // nothing selected
		{"resolve", "x", "--keep", "copy", "--all"},             // copies + all
		{"resolve", "x", "--keep", "copy", "--under", "d/"},     // copies + under
		{"resolve", "--keep", "copy", "--all", "--under", "d/"}, // all + under
		{"resolve", "--keep", "current", "--all"},               // no tty, no --yes
		{"resolve", "--keep", "current", "--under", "github/"},  // no tty, no --yes
	}
	for _, c := range cases {
		f := &fake{conflicts: twoConflicts()}
		code, _, errOut := runTTY(t, f, "", false, append([]string{"pool", "conflicts", "p"}, c...)...)
		if code != 2 || len(f.resolveReqs) != 0 {
			t.Errorf("%v: code %d reqs %d err %q", c, code, len(f.resolveReqs), errOut)
		}
	}
}

func TestResolveUnderSelectsByPrefix(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	code, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "copy", "--under", "github", "--yes")
	if code != 0 || len(f.resolveReqs) != 1 || len(f.resolveReqs[0].Items) != 1 || f.resolveReqs[0].Items[0].Path != "github/a.sync-conflict-1.txt" {
		t.Fatalf("code %d reqs %+v out %q", code, f.resolveReqs, out)
	}
}

func TestResolveAllConfirmation(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	// the prompt and "Aborted." go to stderr, so --json output stays valid
	code, out, errOut := runTTY(t, f, "n\n", true, "--json", "pool", "conflicts", "p", "resolve", "--keep", "current", "--all")
	if code == 0 || len(f.resolveReqs) != 0 || out != "" ||
		!strings.Contains(errOut, "Keep the version in use for 2 files? [y/N]") || !strings.Contains(errOut, "Aborted.") {
		t.Fatalf("code %d reqs %d out %q err %q", code, len(f.resolveReqs), out, errOut)
	}
	f = &fake{conflicts: twoConflicts()}
	code, out, _ = runTTY(t, f, "y\n", true, "pool", "conflicts", "p", "resolve", "--keep", "copy", "--all")
	if strings.Contains(out, "[y/N]") {
		t.Fatalf("prompt on stdout: %q", out)
	}
	if code != 0 || len(f.resolveReqs) != 1 || len(f.resolveReqs[0].Items) != 2 || !strings.Contains(out, "2 resolved, 0 skipped") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestResolveSkippedExitsOne(t *testing.T) {
	f := &fake{conflicts: twoConflicts(), resolveReply: map[string]model.ResolveItemResult{
		"docs/b.sync-conflict-1.txt": {Path: "docs/b.sync-conflict-1.txt", Result: "skipped", Reason: "changed"}}}
	code, out, errOut := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "copy", "--all", "--yes")
	if code != 1 || errOut != "" {
		t.Fatalf("code %d err %q", code, errOut)
	}
	for _, want := range []string{"resolved  github/a.sync-conflict-1.txt", "skipped   docs/b.sync-conflict-1.txt: changed", "1 resolved, 1 skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestResolveUnknownCopyIsNotFoundLocally(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	code, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "nope.txt", "github/a.sync-conflict-1.txt", "--keep", "current")
	if code != 1 || len(f.resolveReqs) != 1 || len(f.resolveReqs[0].Items) != 1 {
		t.Fatalf("code %d reqs %+v", code, f.resolveReqs)
	}
	i1, i2 := strings.Index(out, "skipped   nope.txt: not_found"), strings.Index(out, "resolved  github/")
	if i1 < 0 || i2 < i1 || !strings.Contains(out, "1 resolved, 1 skipped") {
		t.Fatalf("out %q", out)
	}
}

func TestResolveBatchesOf1000(t *testing.T) {
	var v model.ConflictsView
	for i := 0; i < 2500; i++ {
		v.Items = append(v.Items, citem(fmt.Sprintf("d/f%d.sync-conflict-1.txt", i), fmt.Sprintf("d/f%d.txt", i), true))
	}
	f := &fake{conflicts: v}
	code, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	if code != 0 || len(f.resolveReqs) != 3 || len(f.resolveReqs[0].Items) != 1000 || len(f.resolveReqs[2].Items) != 500 {
		t.Fatalf("code %d batches %d", code, len(f.resolveReqs))
	}
	if !strings.Contains(out, "2500 resolved, 0 skipped") {
		t.Fatalf("tail %q", out[len(out)-60:])
	}
}

func TestResolveJSONAndEscape(t *testing.T) {
	f := &fake{conflicts: model.ConflictsView{Items: []model.ConflictItem{citem("e\x1bvil.sync-conflict-1.txt", "e\x1bvil.txt", true)}}}
	_, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "e\x1bvil.sync-conflict-1.txt", "--keep", "current")
	if strings.Contains(out, "\x1b") || !strings.Contains(out, `\x1b`) {
		t.Fatalf("not escaped: %q", out)
	}
	f = &fake{conflicts: twoConflicts()}
	code, out, _ := runTTY(t, f, "", false, "--json", "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	if code != 0 || !strings.Contains(out, `"resolved": 2`) {
		t.Fatalf("code %d json %q", code, out)
	}
}

// (e): copies of one current stay in one request, so the daemon sees the
// ambiguity of take copy; a group bigger than a request is not sent with
// take copy but reported ambiguous.
func TestResolveBatchesKeepGroupsTogether(t *testing.T) {
	var v model.ConflictsView
	for i := 0; i < 999; i++ {
		v.Items = append(v.Items, citem(fmt.Sprintf("d/f%d.sync-conflict-1.txt", i), fmt.Sprintf("d/f%d.txt", i), true))
	}
	// a pair of one current right at the cut
	v.Items = append(v.Items, citem("d/g.sync-conflict-1.txt", "d/g.txt", true), citem("d/g.sync-conflict-2.txt", "d/g.txt", true))
	f := &fake{conflicts: v}
	if code, _, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "copy", "--all", "--yes"); code != 0 {
		t.Fatalf("code %d", code)
	}
	if len(f.resolveReqs) != 2 || len(f.resolveReqs[0].Items) != 999 || len(f.resolveReqs[1].Items) != 2 {
		t.Fatalf("batches %d", len(f.resolveReqs))
	}

	v = model.ConflictsView{Items: []model.ConflictItem{citem("d/x.sync-conflict-0.txt", "d/x.txt", true)}}
	for i := 0; i < resolveBatch+1; i++ {
		v.Items = append(v.Items, citem(fmt.Sprintf("d/big.sync-conflict-%d.txt", i), "d/big.txt", true))
	}
	f = &fake{conflicts: v}
	code, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "copy", "--all", "--yes")
	if code != 1 || len(f.resolveReqs) != 1 || len(f.resolveReqs[0].Items) != 1 {
		t.Fatalf("take copy, big group: code %d reqs %d", code, len(f.resolveReqs))
	}
	if !strings.Contains(out, "skipped   d/big.sync-conflict-0.txt: ambiguous") || !strings.Contains(out, fmt.Sprintf("1 resolved, %d skipped", resolveBatch+1)) {
		t.Fatalf("tail %q", out[len(out)-80:])
	}
	// keep current may cut it: [x], 1000 copies, the last one
	f = &fake{conflicts: v}
	if code, _, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes"); code != 0 || len(f.resolveReqs) != 3 {
		t.Fatalf("keep current, big group: code %d reqs %d", code, len(f.resolveReqs))
	}
}

// (h): when a later request fails, what the earlier ones did is reported
// before the error.
func TestResolveReportsEarlierBatchesOnError(t *testing.T) {
	var v model.ConflictsView
	for i := 0; i < resolveBatch+5; i++ {
		v.Items = append(v.Items, citem(fmt.Sprintf("d/f%d.sync-conflict-1.txt", i), fmt.Sprintf("d/f%d.txt", i), true))
	}
	f := &fake{conflicts: v, resolveFailAt: 2}
	code, out, errOut := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	if code == 0 || !strings.Contains(errOut, "daemon went away") {
		t.Fatalf("code %d err %q", code, errOut)
	}
	for _, want := range []string{"resolved  d/f0.sync-conflict-1.txt", fmt.Sprintf("skipped   d/f%d.sync-conflict-1.txt: not sent", resolveBatch),
		fmt.Sprintf("%d resolved, 5 skipped", resolveBatch)} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	// --json: the unsent results carry their current path as well
	f = &fake{conflicts: v, resolveFailAt: 2}
	_, jout, _ := runTTY(t, f, "", false, "--json", "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	want := fmt.Sprintf(`"current_path": "d/f%d.txt"`, resolveBatch)
	if !strings.Contains(jout, want) {
		t.Errorf("json lacks %s: %q", want, jout)
	}
	// the first request failing: just the error
	f = &fake{conflicts: v, resolveFailAt: 1}
	code, out, _ = runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	if code == 0 || out != "" {
		t.Fatalf("code %d out %q", code, out)
	}
}

// CR-j: a batch also ends before its encoded JSON reaches resolveBatchBytes;
// copies of one current still travel together.
func TestResolveBatchesByteCap(t *testing.T) {
	long := strings.Repeat("x", 2<<10)
	var v model.ConflictsView
	for i := 0; i < 900; i++ {
		v.Items = append(v.Items, citem(fmt.Sprintf("d/%s%d.sync-conflict-1.txt", long, i), fmt.Sprintf("d/%s%d.txt", long, i), true))
		if i%7 == 0 { // a second copy of the same current
			v.Items = append(v.Items, citem(fmt.Sprintf("d/%s%d.sync-conflict-2.txt", long, i), fmt.Sprintf("d/%s%d.txt", long, i), true))
		}
	}
	for _, keep := range []string{"current", "copy"} {
		f := &fake{conflicts: v}
		code, out, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", keep, "--all", "--yes")
		if code != 0 || len(f.resolveReqs) < 2 {
			t.Fatalf("keep %s: code %d batches %d tail %q", keep, code, len(f.resolveReqs), out[max(0, len(out)-80):])
		}
		seen := map[string]int{} // current path -> batch
		total := 0
		for b, req := range f.resolveReqs {
			body, _ := json.Marshal(req)
			envelope, _ := json.Marshal(model.ResolveRequest{Keep: keep, Items: []model.ResolveItem{}})
			if len(body) > resolveBatchBytes+len(envelope) || len(body) > 1<<20 {
				t.Errorf("keep %s: batch %d is %d bytes", keep, b, len(body))
			}
			for _, it := range req.Items {
				cur := strings.Replace(strings.Replace(it.Path, ".sync-conflict-1", "", 1), ".sync-conflict-2", "", 1)
				if prev, ok := seen[cur]; ok && prev != b {
					t.Errorf("keep %s: copies of %q split over batches %d and %d", keep, cur[len(cur)-10:], prev, b)
				}
				seen[cur] = b
				total++
			}
		}
		if total != len(v.Items) {
			t.Errorf("keep %s: sent %d of %d", keep, total, len(v.Items))
		}
	}
}

func TestResolveBatchesByteCapUnit(t *testing.T) {
	cur := func(i int) string { return fmt.Sprint(i / 2) } // pairs share a current
	idx := []int{0, 1, 2, 3, 4, 5}
	enc := func(int) int { return 10 }
	b, big := resolveBatches(idx, cur, 1000, 45, enc, true)
	if len(big) != 0 || fmt.Sprint(b) != "[[0 1 2 3] [4 5]]" {
		t.Fatalf("batches %v big %v", b, big)
	}
	// a group over the byte budget on its own: take copy does not send it,
	// keep current cuts it
	cur = func(int) string { return "same" }
	if b, big = resolveBatches(idx, cur, 1000, 45, enc, true); len(b) != 0 || len(big) != 6 {
		t.Fatalf("take copy: batches %v big %v", b, big)
	}
	if b, big = resolveBatches(idx, cur, 1000, 45, enc, false); len(big) != 0 || fmt.Sprint(b) != "[[0 1 2 3] [4 5]]" {
		t.Fatalf("keep current: batches %v big %v", b, big)
	}
}

// CR-m: a daemon that lists names only (API level 2) cannot resolve.
func TestResolveOldDaemon(t *testing.T) {
	f := &fake{conflicts: model.ConflictsView{Files: []string{"a.sync-conflict-1.txt"}}}
	code, _, errOut := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	if code != 1 || len(f.resolveReqs) != 0 || !strings.Contains(errOut, "older than this CLI") || !strings.Contains(errOut, "restart") {
		t.Fatalf("code %d reqs %d err %q", code, len(f.resolveReqs), errOut)
	}
}

// A current daemon sends an empty, non-nil item list when no listed name
// parses (e.g. "notes.sync-conflict-draft.txt"): that is not an old daemon.
func TestResolveCurrentDaemonWithUnparsedNames(t *testing.T) {
	view := model.ConflictsView{Files: []string{"notes.sync-conflict-draft.txt"}, Items: []model.ConflictItem{}}
	f := &fake{conflicts: view}
	code, out, errOut := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all", "--yes")
	if code != 0 || strings.Contains(errOut, "older") || !strings.Contains(out, "0 resolved, 0 skipped") {
		t.Fatalf("--all: code %d out %q err %q", code, out, errOut)
	}
	f = &fake{conflicts: view}
	code, _, errOut = runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--under", "x", "--yes")
	if code != 1 || strings.Contains(errOut, "older") || !strings.Contains(errOut, "no conflicts below x") {
		t.Fatalf("--under: code %d err %q", code, errOut)
	}
	f = &fake{conflicts: view}
	code, out, errOut = runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "notes.sync-conflict-draft.txt", "--keep", "current")
	if code != 1 || strings.Contains(errOut, "older") || !strings.Contains(out, "skipped   notes.sync-conflict-draft.txt: not_found") {
		t.Fatalf("named: code %d out %q err %q", code, out, errOut)
	}
}

func TestResolveUnderDot(t *testing.T) {
	for _, under := range []string{".", "./", "github/../"} {
		f := &fake{conflicts: twoConflicts()}
		code, _, errOut := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--under", under, "--yes")
		if code != 0 || len(f.resolveReqs) != 1 || len(f.resolveReqs[0].Items) != 2 {
			t.Errorf("%q: code %d reqs %+v err %q", under, code, f.resolveReqs, errOut)
		}
	}
	// a cleaned path: "./github//" selects below github
	f := &fake{conflicts: twoConflicts()}
	code, _, _ := runTTY(t, f, "", false, "pool", "conflicts", "p", "resolve", "--keep", "current", "--under", "./github//", "--yes")
	if code != 0 || len(f.resolveReqs) != 1 || len(f.resolveReqs[0].Items) != 1 {
		t.Fatalf("code %d reqs %+v", code, f.resolveReqs)
	}
}

func TestResolveUnderEmpty(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	code, out, errOut := runTTY(t, f, "", true, "pool", "conflicts", "p", "resolve", "--keep", "current", "--under", "x")
	if code != 1 || len(f.resolveReqs) != 0 || out != "" || !strings.Contains(errOut, "no conflicts below x") || strings.Contains(errOut, "[y/N]") {
		t.Fatalf("code %d reqs %d out %q err %q", code, len(f.resolveReqs), out, errOut)
	}
}

func TestShowIdentical(t *testing.T) {
	f := &fake{diff: model.ConflictDiffView{Item: citem("a.sync-conflict-1.txt", "a.txt", true), Text: true}}
	code, out, _ := run(t, f, "pool", "conflicts", "p", "show", "a.sync-conflict-1.txt")
	if code != 0 || !strings.Contains(out, "The versions are identical.\n") {
		t.Fatalf("code %d out %q", code, out)
	}
}

// The prompt defaults to N: an empty line or EOF declines.
func TestResolveConfirmDefaultsToNo(t *testing.T) {
	for _, in := range []string{"", "\n", "maybe\n"} {
		f := &fake{conflicts: twoConflicts()}
		code, _, errOut := runTTY(t, f, in, true, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all")
		if code != 1 || len(f.resolveReqs) != 0 || !strings.Contains(errOut, "Aborted.") {
			t.Errorf("%q: code %d reqs %d err %q", in, code, len(f.resolveReqs), errOut)
		}
	}
	f := &fake{conflicts: twoConflicts()}
	if code, _, _ := runTTY(t, f, "YES", true, "pool", "conflicts", "p", "resolve", "--keep", "current", "--all"); code != 0 || len(f.resolveReqs) != 1 {
		t.Fatalf("yes without newline: code %d reqs %d", code, len(f.resolveReqs))
	}
}

func TestConflictsUnknownAction(t *testing.T) {
	f := &fake{conflicts: twoConflicts()}
	code, _, errOut := run(t, f, "pool", "conflicts", "p", "frobnicate")
	if code != 2 || !strings.Contains(errOut, `unknown conflicts action "frobnicate"`) {
		t.Fatalf("code %d err %q", code, errOut)
	}
}

// A member's name comes from another device.
func TestConflictsShowEscapesDeviceName(t *testing.T) {
	it := citem("a.sync-conflict-1.txt", "a.txt", true)
	it.InUseBy = "lap\x1b[31m"
	_, out, _ := run(t, &fake{diff: model.ConflictDiffView{Item: it}}, "pool", "conflicts", "p", "show", it.Path)
	if strings.Contains(out, "\x1b") || !strings.Contains(out, `from "lap\x1b[31m"`) {
		t.Fatalf("out %q", out)
	}
}
