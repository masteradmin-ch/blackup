//go:build integration

package integration

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/remote"
)

// fakeSSH writes a stand-in for ssh: it behaves like `ssh <target> <command>`
// against a hub whose authorized_keys forces `blackup remote-serve --device
// <device>`. Like ssh it takes -i/-o/-n/-T options; only the last argument,
// the command, matters.
func fakeSSH(t *testing.T, hub *Node, device string) string {
	t.Helper()
	p := filepath.Join(mkTemp(t, "bkd"), "ssh")
	script := "#!/bin/bash\ncmd=\"${@: -1}\"\nexport BLACKUP_HOME='" + hub.Home + "' SSH_ORIGINAL_COMMAND=\"$cmd\"\nexec '" + hub.program() + "' remote-serve --device '" + device + "'\n"
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// writeScript writes an executable script into a fresh temp dir.
func writeScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(mkTemp(t, "bkd"), "ssh")
	if err := os.WriteFile(p, []byte("#!/bin/bash\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// setSSH points the node's ssh at path. The daemon must not run while its
// config is edited (F20), so it is stopped and started around the edit.
func setSSH(n *Node, path string) {
	n.t.Helper()
	n.Stop()
	n.EditConfig(func(cfg *config.Config) { cfg.SSHPath = path })
	n.Start()
}

func versionsOf(t *testing.T, n *Node, pool, path string) model.VersionsView {
	t.Helper()
	var v model.VersionsView
	n.JSON(&v, "pool", "versions", pool, path)
	return v
}

// backupVersion is the backup version of the given size (contents of
// different sizes are the different versions of the tests).
func backupVersion(v model.VersionsView, size int64) (model.FileVersion, bool) {
	for _, f := range v.Files {
		if f.Source == model.SourceBackup && f.Size == size {
			return f, true
		}
	}
	return model.FileVersion{}, false
}

func backupPoints(v model.VersionsView) []model.FolderPoint {
	var out []model.FolderPoint
	for _, p := range v.Points {
		if p.Source == model.SourceBackup {
			out = append(out, p)
		}
	}
	return out
}

// waitBackupVersion waits until n's list of rel has a backup version of the
// given size, and returns it.
func waitBackupVersion(t *testing.T, n *Node, pool, rel string, size int64) model.FileVersion {
	t.Helper()
	var f model.FileVersion
	Eventually(t, 90*time.Second, fmt.Sprintf("backup version of %s with size %d", rel, size), func() (bool, string) {
		var ok bool
		f, ok = backupVersion(versionsOf(t, n, pool, rel), size)
		return ok, "not yet in a backup"
	})
	return f
}

func readStr(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// cliCode is Node.ExitCode plus the error text (the exit code alone does not
// show why a request was refused). Code -1: the CLI did not run.
func cliCode(n *Node, args ...string) (int, string) {
	_, err := n.CLI(args...)
	if err == nil {
		return 0, ""
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), err.Error()
	}
	return -1, err.Error()
}

// hubWithHistory: A (client) and H (backup hub) share pool p; a.txt goes
// through v1 (2 bytes) -> v2 (9 bytes) -> deleted, sub/ has two files; H has
// archives of each state and kept versions in .stversions. It waits for each
// state by what the versions list shows, not by counting archives.
func hubWithHistory(t *testing.T, editA func(*config.Config)) (c *Cluster, A, H *Node, dirA, dirH string) {
	t.Helper()
	return hubWithHistoryOf(t, "p", editA)
}

// hubWithHistoryOf is hubWithHistory with the pool named pool.
func hubWithHistoryOf(t *testing.T, pool string, editA func(*config.Config)) (c *Cluster, A, H *Node, dirA, dirH string) {
	t.Helper()
	c = NewCluster(t, 2)
	A, H = c.Node(0), c.Node(1)
	H.EditConfig(fastBackup)
	if editA != nil {
		A.EditConfig(editA)
	}
	c.StartAll()
	var code string
	dirA, code = c.CreatePool(A, pool)
	dirH = c.Join(H, code, pool)
	WaitMembers(t, []*Node{A, H}, pool, 2, 90*time.Second)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v1")
	WriteFile(t, filepath.Join(dirA, "sub/x.txt"), "x1")
	WriteFile(t, filepath.Join(dirA, "sub/y.txt"), "y1")
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	setupBackup(t, H, pool) // first archive: v1 and sub/ complete
	waitBackupVersion(t, H, pool, "a.txt", 2)
	time.Sleep(1100 * time.Millisecond)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v2 longer")
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	waitBackupVersion(t, H, pool, "a.txt", 9)
	time.Sleep(1100 * time.Millisecond)
	if err := os.Remove(filepath.Join(dirA, "a.txt")); err != nil {
		t.Fatal(err)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	// the archive of the deleted state: its root has only sub/'s two files
	Eventually(t, 90*time.Second, "backup after the deletion", func() (bool, string) {
		pts := backupPoints(versionsOf(t, H, pool, "."))
		return len(pts) >= 3 && pts[0].Files == 2, "no archive without a.txt yet"
	})
	return
}

// B9: versions of a deleted file and of folders on the hub.
func TestB9VersionsAcrossSources(t *testing.T) {
	needBorg(t)
	_, _, H, _, _ := hubWithHistory(t, nil)

	v := versionsOf(t, H, "p", "a.txt")
	kinds := map[string]int{}
	sizes := map[int64]bool{}
	for _, f := range v.Files {
		kinds[f.Source]++
		if f.Source == model.SourceBackup {
			sizes[f.Size] = true
		}
	}
	// deleted: no current file; Syncthing kept at least the last version;
	// the backups hold exactly the two contents, however many archives
	if v.Kind != model.KindFile || kinds[model.SourceCurrent] != 0 || kinds[model.SourceLocal] == 0 ||
		kinds[model.SourceBackup] != 2 || !sizes[2] || !sizes[9] || kinds[model.SourceHub] != 0 {
		t.Fatalf("%s %+v", v.Kind, v.Files)
	}

	// a folder: one consistent point per archive, plus the current state
	v = versionsOf(t, H, "p", "sub")
	bp := backupPoints(v)
	if v.Kind != model.KindDir || len(bp) < 3 || len(v.Points) != len(bp)+1 || v.Points[0].Source != model.SourceCurrent || v.Points[0].Files != 2 {
		t.Fatalf("%+v", v)
	}
	for _, p := range bp {
		if p.Files != 2 {
			t.Fatalf("sub/ has two files in every archive: %+v", bp)
		}
	}

	// the pool root: the archives with a.txt have three files, the last two
	v = versionsOf(t, H, "p", ".")
	bp = backupPoints(v)
	three := 0
	for _, p := range bp {
		if p.Files == 3 {
			three++
		}
	}
	if v.Kind != model.KindDir || bp[0].Files != 2 || three < 2 {
		t.Fatalf("%+v", v)
	}

	// a path that never existed
	if v = versionsOf(t, H, "p", "nothing/here.txt"); v.Kind != model.KindMissing {
		t.Fatalf("%+v", v)
	}
}

// B10: restore a file, a folder and a structure; to a new folder and in
// place; the replaced file is kept for Syncthing.
func TestB10RestoreFileFolderStructureInPlace(t *testing.T) {
	needBorg(t)
	_, _, H, dirA, dirH := hubWithHistory(t, nil)

	v := versionsOf(t, H, "p", "a.txt")
	v1, ok := backupVersion(v, 2)
	if !ok {
		t.Fatalf("%+v", v.Files)
	}
	// T1 is when "v1" was written; "v2 longer" came at least 1.1 s later.
	t1 := v1.Mtime

	// a file and a folder from one archive, into a new folder
	to := filepath.Join(mkTemp(t, "bkd"), "r")
	var sumTo model.RestoreSummary
	H.JSON(&sumTo, "pool", "restore", "p", "a.txt", "sub", "--version", v1.ID, "--to", to)
	for p, want := range map[string]string{"a.txt": "v1", "sub/x.txt": "x1", "sub/y.txt": "y1"} {
		if got := readStr(filepath.Join(to, p)); got != want {
			t.Fatalf("%s = %q", p, got)
		}
	}
	if sumTo.Files != 3 || sumTo.Replaced != 0 || len(sumTo.Skipped) != 0 || sumTo.Target != to {
		t.Fatalf("%+v", sumTo)
	}

	// the whole structure: the pool root as "."
	to = filepath.Join(mkTemp(t, "bkd"), "root")
	H.MustCLI("pool", "restore", "p", ".", "--version", v1.ID, "--to", to)
	want := map[string]string{"a.txt": "v1", "sub/x.txt": "x1", "sub/y.txt": "y1"}
	for p, w := range want {
		if got := readStr(filepath.Join(to, p)); got != w {
			t.Fatalf("root restore: %s = %q", p, got)
		}
	}
	if got := Tree(t, to); len(got) != len(want) {
		t.Fatalf("root restore holds %v", got)
	}

	// a point in time between v1 and v2 (F21: unambiguous): v1
	at := t1.Add(500 * time.Millisecond).UTC().Format(time.RFC3339Nano)
	to = filepath.Join(mkTemp(t, "bkd"), "at")
	H.MustCLI("pool", "restore", "p", "a.txt", "--at", at, "--to", to)
	if got := readStr(filepath.Join(to, "a.txt")); got != "v1" {
		t.Fatalf("--at %s: %q", at, got)
	}
	// ... and "1s ago" (seconds are valid) is the newest state of a folder
	to = filepath.Join(mkTemp(t, "bkd"), "ago")
	H.MustCLI("pool", "restore", "p", "sub", "--at", "1s", "--to", to)
	if got := readStr(filepath.Join(to, "sub/x.txt")); got != "x1" {
		t.Fatalf("sub --at 1s: %q", got)
	}

	// a target inside the pool is refused, and nothing is created there
	inside := filepath.Join(dirH, "sub", "restored")
	if code, msg := cliCode(H, "pool", "restore", "p", "a.txt", "--version", v1.ID, "--to", inside); code != 2 || !strings.Contains(msg, "outside the pool") {
		t.Fatalf("%d %s", code, msg)
	}
	if _, err := os.Stat(inside); err == nil {
		t.Fatal("a refused restore must create nothing")
	}

	// in place, a deleted file: its newest version comes back and reaches A
	var sumDeleted model.RestoreSummary
	H.JSON(&sumDeleted, "pool", "restore", "p", "a.txt", "--at", "1s", "--in-place")
	if sumDeleted.Files != 1 || sumDeleted.Replaced != 0 || sumDeleted.Target != dirH {
		t.Fatalf("%+v", sumDeleted)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	if got := readStr(filepath.Join(dirA, "a.txt")); got != "v2 longer" {
		t.Fatalf("in place restore must reach the other member: %q", got)
	}

	// in place over an EXISTING file (F22), named by its absolute path: the
	// replaced bytes are kept in .stversions and the old content reaches A
	WriteFile(t, filepath.Join(dirA, "sub/x.txt"), "x2 changed")
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	waitBackupVersion(t, H, "p", "sub/x.txt", int64(len("x2 changed")))
	x1, ok := backupVersion(versionsOf(t, H, "p", "sub/x.txt"), 2)
	if !ok {
		t.Fatal("no backup version x1")
	}
	var sumFile model.RestoreSummary
	H.JSON(&sumFile, "pool", "restore", "p", filepath.Join(dirH, "sub/x.txt"), "--version", x1.ID, "--in-place")
	if sumFile.Files != 1 || sumFile.Replaced != 1 || len(sumFile.Skipped) != 0 {
		t.Fatalf("%+v", sumFile)
	}
	if got := readStr(filepath.Join(dirH, "sub/x.txt")); got != "x1" {
		t.Fatalf("restored in place: %q", got)
	}
	kept, _ := filepath.Glob(filepath.Join(dirH, ".stversions", "sub", "x~*.txt"))
	found := false
	for _, k := range kept {
		found = found || readStr(k) == "x2 changed"
	}
	if !found {
		t.Fatalf("the replaced bytes must be in .stversions: %v", kept)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	if got := readStr(filepath.Join(dirA, "sub/x.txt")); got != "x1" {
		t.Fatalf("in place restore must reach A: %q", got)
	}

	// in place, a FOLDER from its oldest archive (x1, y1): y.txt exists and
	// differs (replaced, old bytes kept), x.txt was deleted (comes back as a
	// new file), new.txt is not in the archive (untouched)
	if err := os.Remove(filepath.Join(dirA, "sub/x.txt")); err != nil {
		t.Fatal(err)
	}
	WriteFile(t, filepath.Join(dirA, "sub/y.txt"), "y2 changed")
	WriteFile(t, filepath.Join(dirA, "sub/new.txt"), "keep me")
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	bp := backupPoints(versionsOf(t, H, "p", "sub"))
	if len(bp) == 0 {
		t.Fatal("no backup points of sub")
	}
	oldest := bp[len(bp)-1] // newest first
	var sumDir model.RestoreSummary
	H.JSON(&sumDir, "pool", "restore", "p", "sub", "--version", oldest.ID, "--in-place")
	if sumDir.Files != 2 || sumDir.Replaced != 1 || len(sumDir.Skipped) != 0 || sumDir.Target != dirH {
		t.Fatalf("%+v", sumDir)
	}
	for p, want := range map[string]string{"sub/x.txt": "x1", "sub/y.txt": "y1", "sub/new.txt": "keep me"} {
		if got := readStr(filepath.Join(dirH, p)); got != want {
			t.Fatalf("after the folder restore %s = %q", p, got)
		}
	}
	keptY, _ := filepath.Glob(filepath.Join(dirH, ".stversions", "sub", "y~*.txt"))
	foundY := false
	for _, k := range keptY {
		foundY = foundY || readStr(k) == "y2 changed"
	}
	if !foundY {
		t.Fatalf("the replaced bytes of y.txt must be in .stversions: %v", keptY)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	for p, want := range map[string]string{"sub/x.txt": "x1", "sub/y.txt": "y1", "sub/new.txt": "keep me"} {
		if got := readStr(filepath.Join(dirA, p)); got != want {
			t.Fatalf("on A after the folder restore %s = %q", p, got)
		}
	}
}

// serveDirect runs `blackup remote-serve --device device` on the hub with
// SSH_ORIGINAL_COMMAND = cmd, as sshd does for the forced command.
func serveDirect(t *testing.T, hub *Node, device, cmd string) (code int, stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, blackupBin, "remote-serve", "--device", device)
	c.Env = append(os.Environ(), "BLACKUP_HOME="+hub.Home, "SSH_ORIGINAL_COMMAND="+cmd)
	var o, e bytes.Buffer
	c.Stdout, c.Stderr = &o, &e
	err := c.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, o.String(), e.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), o.String(), e.String()
	}
	t.Fatalf("remote-serve did not run: %v", err)
	return
}

// rawRequest builds a request command like remote.Encode, but without
// checking it, so that malformed ones can be sent too.
func rawRequest(json string) string {
	return remote.Prefix + base64.RawURLEncoding.EncodeToString([]byte(json))
}

// B11: the client lists and restores through the hub; non-members, foreign
// commands and malicious archives are refused.
func TestB11ClientRestoresThroughHub(t *testing.T) {
	needBorg(t)
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not installed")
	}
	// an umlaut and a space: the archive name starts with "_" (final
	// review I2) and must still travel to the client
	const pn = "Über p"
	_, A, H, dirA, dirH := hubWithHistoryOf(t, pn, nil)
	poolID := H.Pool(pn).ID
	setSSH(A, fakeSSH(t, H, A.ID))
	var rv model.RemoteView
	A.JSON(&rv, "backup", "remote", "set", "hub")
	if !rv.Configured || rv.Target != "hub" || rv.Device != A.ID ||
		rv.KeyFile != filepath.Join(A.Home, "remote", "id_ed25519") ||
		!strings.Contains(rv.AuthorizedKeysLine, `remote-serve --device `+A.ID) {
		t.Fatalf("%+v", rv)
	}
	if fi, err := os.Stat(rv.KeyFile); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("restore key: %v %v", fi, err)
	}

	// the client sees its own, the hub's kept and the hub's backup versions
	v := versionsOf(t, A, pn, "a.txt")
	var hubV, bk model.FileVersion
	for _, f := range v.Files {
		switch {
		case f.Source == model.SourceHub:
			hubV = f
		case f.Source == model.SourceBackup && f.Size == 2:
			bk = f
		}
	}
	if hubV.ID == "" || bk.ID == "" || v.Kind != model.KindFile {
		t.Fatalf("client must see hub versions: %+v %v", v.Files, v.Notes)
	}
	for _, f := range v.Files {
		if f.Source == model.SourceCurrent {
			t.Fatalf("a.txt is deleted: %+v", f)
		}
	}
	// the client can browse a folder through the hub as well
	if bp := backupPoints(versionsOf(t, A, pn, "sub")); len(bp) < 3 {
		t.Fatalf("hub points of sub: %+v", bp)
	}

	// restore from the hub's backup, from its kept version, and by time
	to := filepath.Join(mkTemp(t, "bkd"), "r")
	A.MustCLI("pool", "restore", pn, "a.txt", "--version", bk.ID, "--to", to)
	if got := readStr(filepath.Join(to, "a.txt")); got != "v1" {
		t.Fatalf("%q", got)
	}
	to = filepath.Join(mkTemp(t, "bkd"), "hubv")
	A.MustCLI("pool", "restore", pn, "a.txt", "--version", hubV.ID, "--to", to)
	wantHub := map[int64]string{2: "v1", 9: "v2 longer"}[hubV.Size]
	if got := readStr(filepath.Join(to, "a.txt")); wantHub == "" || got != wantHub {
		t.Fatalf("hub version %+v restored as %q", hubV, got)
	}
	at := bk.Mtime.Add(500 * time.Millisecond).UTC().Format(time.RFC3339Nano)
	to = filepath.Join(mkTemp(t, "bkd"), "at")
	A.MustCLI("pool", "restore", pn, "a.txt", "--at", at, "--to", to)
	if got := readStr(filepath.Join(to, "a.txt")); got != "v1" {
		t.Fatalf("--at %s through the hub: %q", at, got)
	}
	to = filepath.Join(mkTemp(t, "bkd"), "ago")
	A.MustCLI("pool", "restore", pn, "sub", "--at", "1s", "--to", to)
	if got := readStr(filepath.Join(to, "sub/y.txt")); got != "y1" {
		t.Fatalf("sub --at 1s through the hub: %q", got)
	}

	// the hub cannot be reached: lists say so, --at refuses instead of
	// guessing from what the client has (no silent local fallback)
	setSSH(A, writeScript(t, "echo 'ssh: connect to host hub port 22: Connection refused' >&2\nexit 255\n"))
	vDown := versionsOf(t, A, pn, "a.txt")
	if !strings.Contains(strings.Join(vDown.Notes, "|"), "not reachable") {
		t.Fatalf("%v", vDown.Notes)
	}
	down := filepath.Join(mkTemp(t, "bkd"), "down")
	if code, msg := cliCode(A, "pool", "restore", pn, "a.txt", "--at", "1s", "--to", down); code != 2 || !strings.Contains(msg, "not reachable") {
		t.Fatalf("%d %s", code, msg)
	}
	if _, err := os.Stat(down); err == nil {
		t.Fatal("a refused restore must create nothing")
	}

	// a device that is not a member is refused (the daemon of A asks as it)
	stranger := strings.Repeat("Z", 7) + A.ID[7:]
	setSSH(A, fakeSSH(t, H, stranger))
	vStranger := versionsOf(t, A, pn, "a.txt")
	if !strings.Contains(strings.Join(vStranger.Notes, "|"), "not a member") {
		t.Fatalf("%v", vStranger.Notes)
	}
	for _, f := range vStranger.Files {
		if f.Source == model.SourceHub || f.Source == model.SourceBackup {
			t.Fatalf("a non-member gets nothing from the hub: %+v", f)
		}
	}

	// what remote-serve itself refuses, with exit code 2 and no side effect
	archive, hasPrefix := strings.CutPrefix(bk.ID, model.SourceBackup+":")
	if !hasPrefix {
		t.Fatalf("a backup version id is backup:<archive>: %q", bk.ID)
	}
	sentinel := filepath.Join(mkTemp(t, "bkd"), "pwned")
	treeA, treeH := Tree(t, dirA), Tree(t, dirH)
	okReq, err := remote.Encode(model.RemoteRequest{Op: "versions", Pool: poolID, Path: "a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := serveDirect(t, H, A.ID, okReq); code != 0 || !strings.Contains(out, `"kind":"file"`) {
		t.Fatalf("a member's request must work: %d %q %q", code, out, errOut)
	}
	forbidden := map[string]struct {
		device, cmd, want string
	}{
		"shell command":    {A.ID, "ls -la", "may only be used by blackup"},
		"shell injection":  {A.ID, "touch " + sentinel, "may only be used by blackup"},
		"prefix + command": {A.ID, remote.Prefix + "x; touch " + sentinel, "malformed"},
		"unknown op":       {A.ID, rawRequest(`{"op":"shell","path":"x"}`), "not allowed"},
		"unknown field":    {A.ID, rawRequest(`{"op":"alarms","cmd":"touch ` + sentinel + `"}`), "malformed"},
		"extra field":      {A.ID, rawRequest(`{"op":"alarms","pool":"` + poolID + `"}`), "does not take"},
		"path escape":      {A.ID, rawRequest(`{"op":"export","pool":"` + poolID + `","paths":["../x"],"version":"backup:abc"}`), "path"},
		"absolute path":    {A.ID, rawRequest(`{"op":"versions","pool":"` + poolID + `","path":"/etc/passwd"}`), "path"},
		"local version":    {A.ID, rawRequest(`{"op":"export","pool":"` + poolID + `","paths":["a.txt"],"version":"local:a~20260101-000000.txt"}`), "hub: or backup:"},
		"archive option":   {A.ID, rawRequest(`{"op":"export","pool":"` + poolID + `","paths":["a.txt"],"version":"backup:--help"}`), "not found"},
		"archive ..":       {A.ID, rawRequest(`{"op":"export","pool":"` + poolID + `","paths":["a.txt"],"version":"backup:.."}`), "hub: or backup:"},
		"stranger lists":   {stranger, okReq, "not a member"},
		"stranger exports": {stranger, rawRequest(`{"op":"export","pool":"` + poolID + `","paths":["a.txt"],"version":"backup:` + archive + `"}`), "not a member"},
		"stranger alarms":  {stranger, rawRequest(`{"op":"alarms"}`), "not a member of any pool"},
		"invalid device":   {"nonsense", okReq, "invalid device"},
	}
	for name, c := range forbidden {
		code, out, errOut := serveDirect(t, H, c.device, c.cmd)
		if code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q (want %q)", name, code, out, errOut, c.want)
		}
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("a refused command must not run")
	}
	if ok, why := equalTrees(treeA, Tree(t, dirA)); !ok {
		t.Fatalf("pool of A changed: %s", why)
	}
	if ok, why := equalTrees(treeH, Tree(t, dirH)); !ok {
		t.Fatalf("pool of H changed: %s", why)
	}

	// a malicious tar from a fake hub cannot escape the target: a path with
	// "..", an absolute one and a link out of the target (named like the
	// requested file) are all skipped
	outside := mkTemp(t, "bkd")
	victim := filepath.Join(outside, "victim")
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range []*tar.Header{
		{Name: "../evil", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644},
		{Name: victim, Typeflag: tar.TypeReg, Size: 1, Mode: 0o644},
		{Name: "a.txt", Typeflag: tar.TypeSymlink, Linkname: "../../x", Mode: 0o777},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			tw.Write([]byte("x"))
		}
	}
	tw.Close()
	evilTar := filepath.Join(mkTemp(t, "bkd"), "evil.tar")
	if err := os.WriteFile(evilTar, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	setSSH(A, writeScript(t, "cat '"+evilTar+"'\n"))
	// to2 lies two folders deep, so that every aimed-at place is inside a
	// folder of this test: "../evil" is base/a/b/evil, the link target
	// "../../x" (relative to the link in to2) is base/a/x.
	base := mkTemp(t, "bkd")
	beside := filepath.Join(base, "a", "b")
	if err := os.MkdirAll(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	to2 := filepath.Join(beside, "r2")
	var sumEvil model.RestoreSummary
	A.JSON(&sumEvil, "pool", "restore", pn, "a.txt", "--version", bk.ID, "--to", to2)
	if sumEvil.Files != 0 || sumEvil.Links != 0 || len(sumEvil.Skipped) != 3 {
		t.Fatalf("%+v", sumEvil)
	}
	if es, _ := os.ReadDir(beside); len(es) != 1 || es[0].Name() != "r2" {
		t.Fatalf("nothing may be written beside the target: %v", es)
	}
	if es, _ := os.ReadDir(filepath.Dir(beside)); len(es) != 1 || es[0].Name() != "b" {
		t.Fatalf("nothing may be written where the link pointed: %v", es)
	}
	if es, _ := os.ReadDir(to2); len(es) != 0 {
		t.Fatalf("nothing may be written into the target: %v", es)
	}
	if es, _ := os.ReadDir(outside); len(es) != 0 {
		t.Fatalf("an absolute path must not be followed: %v", es)
	}
	for _, aimed := range []string{filepath.Join(beside, "evil"), victim, filepath.Join(base, "a", "x"), filepath.Join(to2, "a.txt")} {
		if _, err := os.Lstat(aimed); err == nil {
			t.Fatalf("%s must not exist", aimed)
		}
	}

	// a stream without tar's end marker is a failed restore, not a short one
	var cut bytes.Buffer
	tw = tar.NewWriter(&cut)
	tw.WriteHeader(&tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Size: 2, Mode: 0o644})
	tw.Write([]byte("v1"))
	tw.Flush() // no Close: no end marker
	cutTar := filepath.Join(mkTemp(t, "bkd"), "cut.tar")
	if err := os.WriteFile(cutTar, cut.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	setSSH(A, writeScript(t, "cat '"+cutTar+"'\n"))
	to3 := filepath.Join(mkTemp(t, "bkd"), "r3")
	if code, msg := cliCode(A, "pool", "restore", pn, "a.txt", "--version", bk.ID, "--to", to3); code == 0 || !strings.Contains(msg, "end-of-archive") {
		t.Fatalf("%d %s", code, msg)
	}
}
