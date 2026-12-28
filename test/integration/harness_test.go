//go:build integration

// Package integration runs real blackup daemons with real Syncthing
// instances against each other. Every node lives in its own temp dirs and
// talks to the others only through testnet proxies, so tests can cut and
// heal links. Run with `make integration`.
package integration

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/testnet"
)

const (
	cliTimeout     = 60 * time.Second
	startTimeout   = 90 * time.Second
	stopTimeout    = 30 * time.Second
	pollInterval   = 250 * time.Millisecond
	logTailLines   = 300
	notSyncedText  = "not yet synced"
	stPIDFileName  = "blackup-syncthing.pid" // written by internal/syncthing.Supervisor
	daemonLogName  = "daemon.log"
	configFileName = "config.json"
)

var blackupBin string

// tempDirs records every temp dir this test process created for nodes, so
// sweepLeftovers can find processes that belong to this run (and only to it).
var tempDirs struct {
	sync.Mutex
	list []string
}

// staleDirRE matches exactly the names os.MkdirTemp("", prefix) produces for
// this harness's own prefixes (mkTemp's "bkn"/"bkd" node dirs, TestMain's
// "bkbin" build dir): the prefix followed by MkdirTemp's decimal random
// suffix, nothing else — so an unrelated directory that merely starts with
// "bkn" (or one of this harness's own dirs with a suffix appended by
// something else) is never a candidate.
var staleDirRE = regexp.MustCompile(`^(bkn|bkd|bkbin)\d+$`)

// sweepStaleTempDirs removes this harness's temp dirs left behind by an
// earlier run that never got to run its own cleanup — most commonly `go
// test -timeout` firing before TestMain's post-run sweepLeftovers, or the
// test binary being killed from outside. A dir is only removed once it is
// both older than staleAge (so a slow, still-running concurrent run of this
// same suite is never touched) and not referenced by any live process's
// cmdline (the stronger, sufficient check on its own, but the age check
// keeps this from ever attempting to touch a directory created moments ago).
func sweepStaleTempDirs(root string, staleAge time.Duration) {
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-staleAge)
	for _, e := range ents {
		if !e.IsDir() || !staleDirRE.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		path := filepath.Join(root, e.Name())
		if processCmdlineReferences(path) {
			continue
		}
		fmt.Fprintf(os.Stderr, "sweeping stale integration test dir from an earlier run: %s\n", path)
		os.RemoveAll(path)
	}
}

// processCmdlineReferences reports whether any live process's command line
// contains path as a substring.
func processCmdlineReferences(path string) bool {
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if strings.Contains(strings.ReplaceAll(string(b), "\x00", " "), path) {
			return true
		}
	}
	return false
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("syncthing"); err != nil {
		fmt.Fprintln(os.Stderr, "integration tests need syncthing in PATH")
		os.Exit(1)
	}
	sweepStaleTempDirs(os.TempDir(), time.Hour)
	dir, err := os.MkdirTemp("", "bkbin")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	blackupBin = filepath.Join(dir, "blackup")
	out, err := exec.Command("go", "build", "-race", "-o", blackupBin, "github.com/masteradmin-ch/blackup/cmd/blackup").CombinedOutput()
	if err != nil {
		os.RemoveAll(dir)
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	sweepLeftovers()
	os.RemoveAll(dir)
	os.Exit(code)
}

// sweepLeftovers kills processes of this run that survived their test
// (daemons via the blackup binary path, Syncthings via their node home) and
// removes node temp dirs. Normally t.Cleanup has done this already. When
// `go test -timeout` fires, the binary panics and neither t.Cleanup nor this
// sweep runs; that case is covered by Pdeathsig (see Node.Start).
func sweepLeftovers() {
	tempDirs.Lock()
	markers := append([]string{blackupBin}, tempDirs.list...)
	tempDirs.Unlock()
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		cmdline := strings.ReplaceAll(string(b), "\x00", " ")
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p)))
		if err != nil || pid == os.Getpid() {
			continue
		}
		if slices.ContainsFunc(markers, func(m string) bool { return strings.Contains(cmdline, m) }) {
			fmt.Fprintf(os.Stderr, "killing leftover process %d: %s\n", pid, cmdline)
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	for _, d := range markers[1:] {
		os.RemoveAll(d)
	}
}

// Node is one device: a blackup daemon (plus its Syncthing) with its own
// BLACKUP_HOME and a separate DataRoot for pool folders.
//
// A Node (like its Cluster) is bound to the *testing.T passed to NewCluster
// and reports failures there: use one cluster per top-level test and do not
// drive it from t.Run subtests.
type Node struct {
	t        *testing.T
	Name     string // "A", "B", ...; the device name is "node-" + Name
	Home     string // BLACKUP_HOME
	DataRoot string // parent of all pool folders of this node
	ID       string // Syncthing device ID
	Port     int    // Syncthing listen port on 127.0.0.1
	bin      string // the program; "" is the build under test
	extraEnv []string
	cmd      *exec.Cmd
	done     chan struct{}
	// reserved holds Port until the first Start, so no other listener
	// (e.g. a proxy of this cluster) can take it meanwhile.
	reserved net.Listener
}

// Cluster is a set of nodes connected pairwise through testnet proxies.
// One cluster per top-level test; do not use it from t.Run subtests.
type Cluster struct {
	t     *testing.T
	Nodes []*Node
	links map[[2]int]testnet.Link
}

// reservePort returns an open listener on a free port; closing it hands
// the port over to Syncthing.
func reservePort(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func mkTemp(t *testing.T, prefix string) string {
	t.Helper()
	// Short paths on purpose: the daemon's unix socket lives in Home and
	// socket paths are limited to ~108 bytes.
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatal(err)
	}
	tempDirs.Lock()
	tempDirs.list = append(tempDirs.list, dir)
	tempDirs.Unlock()
	return dir
}

// NewCluster prepares n nodes (identities, proxies, config.json) without
// starting them. Everything is torn down in t.Cleanup, also on failure.
func NewCluster(t *testing.T, n int) *Cluster {
	t.Helper()
	c := &Cluster{t: t, links: map[[2]int]testnet.Link{}}
	t.Cleanup(c.cleanup)
	for i := range n {
		node := &Node{t: t, Name: string(rune('A' + i))}
		c.Nodes = append(c.Nodes, node)
		node.Home = mkTemp(t, "bkn")
		node.DataRoot = mkTemp(t, "bkd")
		node.ID = generateIdentity(t, filepath.Join(node.Home, "syncthing"))
		node.reserved = reservePort(t)
		node.Port = node.reserved.Addr().(*net.TCPAddr).Port
	}
	for i := range n {
		for j := i + 1; j < n; j++ {
			ab := newProxy(t, c.Nodes[j].Port)
			ba := newProxy(t, c.Nodes[i].Port)
			c.links[[2]int{i, j}] = testnet.Link{AB: ab, BA: ba}
		}
	}
	for i, node := range c.Nodes {
		noUpdates := false // tests must not ask GitHub
		cfg := config.Config{
			UpdateCheck:            &noUpdates,
			DeviceName:             "node-" + node.Name,
			DefaultPoolDir:         node.DataRoot,
			ListenAddresses:        []string{fmt.Sprintf("tcp://127.0.0.1:%d", node.Port)},
			DisableGlobalDiscovery: true,
			DisableLocalDiscovery:  true,
			DisableRelays:          true,
			DisableNAT:             true,
			PeerAddresses:          map[string][]string{},
			ReconcileIntervalS:     2,
			JoinProbeTimeoutS:      20,
			JoinBanS:               5,
			JoinRejectAfterS:       20,
			LeaveNotifyTimeoutS:    120,
			RemovalNoticeS:         600,
			FSWatcherDelayS:        1,
			ReconnectIntervalS:     2,
		}
		for j, other := range c.Nodes {
			if i != j {
				cfg.PeerAddresses[other.ID] = []string{"tcp://" + c.dialProxy(i, j).Addr()}
			}
		}
		if err := cfg.Save(filepath.Join(node.Home, configFileName)); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func generateIdentity(t *testing.T, stHome string) string {
	t.Helper()
	if out, err := exec.Command("syncthing", "generate", "--home="+stHome).CombinedOutput(); err != nil {
		t.Fatalf("syncthing generate: %v %s", err, out)
	}
	out, err := exec.Command("syncthing", "device-id", "--home="+stHome).Output()
	if err != nil {
		t.Fatalf("syncthing device-id: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func newProxy(t *testing.T, targetPort int) *testnet.Proxy {
	t.Helper()
	p, err := testnet.NewProxy(fmt.Sprintf("127.0.0.1:%d", targetPort))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// cleanup stops every node, closes all proxies and removes all temp dirs.
// On failure it first logs each node's status JSON and daemon log tail.
func (c *Cluster) cleanup() {
	if c.t.Failed() {
		for _, node := range c.Nodes {
			node.dumpDiagnostics()
		}
	}
	for _, node := range c.Nodes {
		node.Stop()
		node.killOrphanSyncthing()
		node.releasePort()
	}
	for _, l := range c.links {
		l.AB.Close()
		l.BA.Close()
	}
	for _, node := range c.Nodes {
		for _, dir := range []string{node.Home, node.DataRoot} {
			if dir != "" {
				os.RemoveAll(dir)
			}
		}
	}
}

// dialProxy is the proxy node i uses to reach node j.
func (c *Cluster) dialProxy(i, j int) *testnet.Proxy {
	if i < j {
		return c.links[[2]int{i, j}].AB
	}
	return c.links[[2]int{j, i}].BA
}

func (c *Cluster) Node(i int) *Node { return c.Nodes[i] }

// Link returns the proxies between nodes i and j; Cut/Restore act on both directions.
func (c *Cluster) Link(i, j int) testnet.Link {
	if i > j {
		i, j = j, i
	}
	return c.links[[2]int{i, j}]
}

// Isolate cuts node i off from all other nodes.
func (c *Cluster) Isolate(i int) {
	for j := range c.Nodes {
		if j != i {
			c.Link(i, j).Cut()
		}
	}
}

// Heal restores all links of node i.
func (c *Cluster) Heal(i int) {
	for j := range c.Nodes {
		if j != i {
			c.Link(i, j).Restore()
		}
	}
}

func (c *Cluster) StartAll() {
	for _, n := range c.Nodes {
		n.Start()
	}
}

func (n *Node) env() []string {
	return append(append(os.Environ(), "BLACKUP_HOME="+n.Home), n.extraEnv...)
}

func (n *Node) program() string {
	if n.bin != "" {
		return n.bin
	}
	return blackupBin
}

// Start launches the daemon and waits until its API answers.
func (n *Node) Start() {
	n.t.Helper()
	if n.running() {
		n.t.Fatalf("node %s already running", n.Name)
	}
	n.releasePort()
	logf, err := os.OpenFile(filepath.Join(n.Home, daemonLogName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		n.t.Fatal(err)
	}
	cmd := exec.Command(n.program(), "daemon")
	cmd.Env = append(n.env(), "BLACKUP_LOG_LEVEL=debug") // verbose logs for failure diagnostics
	cmd.Stdout, cmd.Stderr = logf, logf
	// If the test binary dies without running t.Cleanup (e.g. `go test
	// -timeout` fired), the daemon gets SIGTERM and stops its Syncthing.
	// Pdeathsig fires when the forking OS *thread* exits, not the process;
	// the Go runtime keeps its threads alive as long as nothing calls
	// runtime.LockOSThread, which these tests do not.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		logf.Close()
		n.t.Fatal(err)
	}
	done := make(chan struct{})
	n.cmd, n.done = cmd, done
	go func() { cmd.Wait(); logf.Close(); close(done) }()
	Eventually(n.t, startTimeout, "daemon "+n.Name+" up", func() (bool, string) {
		if !n.running() {
			n.t.Fatalf("daemon %s exited during start: %v\n%s", n.Name, cmd.ProcessState, n.logTail())
		}
		_, err := n.CLI("status")
		return err == nil, fmt.Sprint(err)
	})
}

// EditConfig changes the node's config.json. Only while the daemon is stopped.
func (n *Node) EditConfig(edit func(*config.Config)) {
	n.t.Helper()
	if n.running() {
		n.t.Fatalf("node %s: EditConfig while the daemon runs", n.Name)
	}
	p := filepath.Join(n.Home, configFileName)
	cfg, err := config.Load(p)
	if err != nil {
		n.t.Fatal(err)
	}
	edit(&cfg)
	if err := cfg.Save(p); err != nil {
		n.t.Fatal(err)
	}
}

func (n *Node) releasePort() {
	if n.reserved != nil {
		n.reserved.Close()
		n.reserved = nil
	}
}

func (n *Node) running() bool {
	if n.cmd == nil {
		return false
	}
	select {
	case <-n.done:
		return false
	default:
		return true
	}
}

// Stop terminates the daemon gracefully (SIGTERM), killing it after a grace period.
func (n *Node) Stop() {
	if !n.running() {
		return
	}
	n.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-n.done:
	case <-time.After(stopTimeout):
		n.t.Logf("daemon %s ignored SIGTERM for %v, killing it", n.Name, stopTimeout)
		n.cmd.Process.Kill()
		<-n.done
	}
}

// Kill simulates a crash (SIGKILL); Syncthing dies with it via Pdeathsig.
func (n *Node) Kill() {
	if !n.running() {
		return
	}
	n.cmd.Process.Kill()
	<-n.done
}

// killOrphanSyncthing kills a Syncthing left behind by a crashed daemon.
// Pdeathsig should already have done so; this is the safety net that keeps
// test runs from leaking processes.
func (n *Node) killOrphanSyncthing() {
	b, err := os.ReadFile(filepath.Join(n.Home, "syncthing", stPIDFileName))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !strings.Contains(string(cmdline), n.Home) {
		return // gone, or the PID now belongs to someone else
	}
	n.t.Logf("killing orphaned syncthing %d of node %s", pid, n.Name)
	syscall.Kill(pid, syscall.SIGKILL)
}

func (n *Node) SyncthingPID() int {
	n.t.Helper()
	var st model.StatusView
	n.JSON(&st, "status")
	return st.Syncthing.PID
}

// KillSyncthing SIGKILLs the node's Syncthing; the daemon should restart it.
func (n *Node) KillSyncthing() {
	n.t.Helper()
	pid := n.SyncthingPID()
	if pid <= 0 {
		n.t.Fatal("syncthing not running")
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		n.t.Fatal(err)
	}
}

// CLI runs the blackup CLI against this node and returns stdout. The error
// carries the exit status (*exec.ExitError in its chain) and stderr.
func (n *Node) CLI(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, n.program(), args...)
	cmd.Env = n.env()
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("node %s: blackup %s: %w: %s", n.Name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func (n *Node) MustCLI(args ...string) string {
	n.t.Helper()
	out, err := n.CLI(args...)
	if err != nil {
		n.t.Fatal(err)
	}
	return out
}

// MustCLIRetry is MustCLI for actions that append to this device's ledger:
// right after a join those are refused with "not yet synced" until the
// control folder is in sync with a connected member, so it retries that
// (and only that) until timeout.
func (n *Node) MustCLIRetry(timeout time.Duration, args ...string) string {
	n.t.Helper()
	var out string
	Eventually(n.t, timeout, "blackup "+strings.Join(args, " ")+" on "+n.Name, func() (bool, string) {
		var err error
		out, err = n.CLI(args...)
		// notSyncedText comes from Manager.ownLogSafe in internal/pool/manager.go.
		if err != nil && !strings.Contains(err.Error(), notSyncedText) {
			n.t.Fatal(err)
		}
		return err == nil, fmt.Sprint(err)
	})
	return out
}

// ExitCode runs the CLI and returns its exit code (-1 if it did not run).
func (n *Node) ExitCode(args ...string) int {
	_, err := n.CLI(args...)
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}

// JSON runs the CLI with --json and decodes stdout into v.
func (n *Node) JSON(v any, args ...string) {
	n.t.Helper()
	out := n.MustCLI(append(args, "--json")...)
	if err := json.Unmarshal([]byte(out), v); err != nil {
		n.t.Fatalf("decode %q: %v", out, err)
	}
}

// Pool returns `pool show <name>`, failing the test on error.
func (n *Node) Pool(name string) model.PoolDetail {
	n.t.Helper()
	var d model.PoolDetail
	n.JSON(&d, "pool", "show", name)
	return d
}

// TryPool is Pool without failing: for polling while a pool may not exist yet.
func (n *Node) TryPool(name string) (model.PoolDetail, error) {
	var d model.PoolDetail
	out, err := n.CLI("pool", "show", name, "--json")
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		return d, fmt.Errorf("decode %q: %w", out, err)
	}
	return d, nil
}

// MemberIDs returns the sorted device IDs of pool's members as n sees them.
func (n *Node) MemberIDs(pool string) []string {
	n.t.Helper()
	var ids []string
	for _, m := range n.Pool(pool).MemberList {
		ids = append(ids, m.Device)
	}
	slices.Sort(ids)
	return ids
}

// Dir is the conventional pool folder of pool name on this node.
func (n *Node) Dir(name string) string { return filepath.Join(n.DataRoot, name) }

func (n *Node) logTail() string {
	f, err := os.Open(filepath.Join(n.Home, daemonLogName))
	if err != nil {
		return fmt.Sprintf("(no log: %v)", err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > logTailLines {
			lines = lines[1:]
		}
	}
	return strings.Join(lines, "\n")
}

func (n *Node) dumpDiagnostics() {
	if n.running() {
		out, err := n.CLI("status", "--json")
		n.t.Logf("---- status of node %s (err=%v) ----\n%s", n.Name, err, out)
		out, err = n.CLI("pool", "list", "--json")
		n.t.Logf("---- pools of node %s (err=%v) ----\n%s", n.Name, err, out)
	}
	n.t.Logf("---- last log lines of node %s (home=%s data=%s) ----\n%s", n.Name, n.Home, n.DataRoot, n.logTail())
}

// CreatePool creates pool name at n.Dir(name) and returns the dir and invite code.
func (c *Cluster) CreatePool(n *Node, name string) (dir, code string) {
	c.t.Helper()
	var res model.CreateResult
	dir = n.Dir(name)
	n.JSON(&res, "pool", "create", name, "--path", dir)
	if res.Code == "" {
		c.t.Fatalf("pool create %s on %s returned no invite code", name, n.Name)
	}
	return dir, res.Code
}

// Join joins n into the pool of code at n.Dir(name) and returns the dir.
func (c *Cluster) Join(n *Node, code, name string) string {
	c.t.Helper()
	dir := n.Dir(name)
	n.MustCLI("pool", "join", code, "--path", dir)
	return dir
}

// Eventually polls cond until it returns true or timeout passes; detail of
// the last poll ends up in the failure message.
func Eventually(t *testing.T, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, detail := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout after %v waiting for %s: %s", timeout, what, detail)
		}
		time.Sleep(pollInterval)
	}
}

// WaitMember waits until n is a full member of pool.
func WaitMember(t *testing.T, n *Node, pool string, timeout time.Duration) {
	t.Helper()
	waitStatus(t, n, pool, "member", timeout)
}

// waitStatus waits until n reports status (member, removed, ...) for pool.
func waitStatus(t *testing.T, n *Node, pool, status string, timeout time.Duration) {
	t.Helper()
	Eventually(t, timeout, n.Name+" "+status+" in "+pool, func() (bool, string) {
		d, err := n.TryPool(pool)
		if err != nil {
			return false, err.Error()
		}
		return d.Status == status, "status=" + d.Status
	})
}

// WaitMembers waits until every node is a member of pool and sees count members.
func WaitMembers(t *testing.T, nodes []*Node, pool string, count int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for _, n := range nodes {
		Eventually(t, time.Until(deadline), fmt.Sprintf("%s sees %d members in %s", n.Name, count, pool), func() (bool, string) {
			d, err := n.TryPool(pool)
			if err != nil {
				return false, err.Error()
			}
			return d.Status == "member" && d.Members == count, fmt.Sprintf("status=%s members=%d", d.Status, d.Members)
		})
	}
}

var alwaysExcluded = []string{".stfolder", ".stversions", ".stignore"}

// Tree hashes all regular files below dir (relative path -> SHA-256),
// leaving out Syncthing's own files and the given excluded paths.
// Exclusions are paths relative to dir, matched from the root only:
// "node_modules" skips dir/node_modules but not dir/sub/node_modules.
// Directories (including empty ones) and symlinks are not part of the tree.
func Tree(t *testing.T, dir string, exclude ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	skip := append(append([]string{}, alwaysExcluded...), exclude...)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // vanished while walking (e.g. a Syncthing temp file)
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		for _, s := range skip {
			if rel == s || strings.HasPrefix(rel, s+string(filepath.Separator)) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".syncthing.") {
			return nil
		}
		sum, err := hashFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		out[rel] = sum
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func equalTrees(a, b map[string]string) (bool, string) {
	for k, v := range a {
		w, ok := b[k]
		if !ok {
			return false, "missing: " + k
		}
		if w != v {
			return false, "differs: " + k
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			return false, "extra: " + k
		}
	}
	return true, ""
}

// WaitConverged waits until all dirs hold identical files, twice in a row.
// It compares Tree results only, so empty directories and symlinks are
// ignored, and all dirs being empty (or missing) counts as converged:
// callers should assert expected content separately.
func WaitConverged(t *testing.T, timeout time.Duration, exclude []string, dirs ...string) {
	t.Helper()
	stable := 0
	Eventually(t, timeout, "folders converged", func() (bool, string) {
		first := Tree(t, dirs[0], exclude...)
		for _, d := range dirs[1:] {
			if ok, why := equalTrees(first, Tree(t, d, exclude...)); !ok {
				stable = 0
				return false, d + " vs " + dirs[0] + ": " + why
			}
		}
		stable++
		return stable >= 2, "stabilizing"
	})
}

func WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func WriteFileAt(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	WriteFile(t, path, content)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func ReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSweepStaleTempDirsRemovesOldUnreferencedDirsOnly covers triage item
// T20: a stale harness temp dir (exactly matching an os.MkdirTemp("",
// prefix) name for one of this suite's own prefixes) is swept only when it
// is both older than the given age and not referenced by any live process.
// A fresh dir, a dir with a matching prefix but still referenced by a live
// process, a dir with an unrelated prefix, and a dir that merely starts with
// one of the prefixes without matching MkdirTemp's exact shape are all left
// alone.
func TestSweepStaleTempDirsRemovesOldUnreferencedDirsOnly(t *testing.T) {
	root := t.TempDir() // isolated scan root: never touches the real os.TempDir()
	old := time.Now().Add(-2 * time.Hour)

	mk := func(name string, mtime time.Time) string {
		p := filepath.Join(root, name)
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return p
	}

	stale := mk("bkn1234567890", old) // exactly what os.MkdirTemp("", "bkn") produces
	fresh := mk("bkd9876543210", time.Now())
	unrelated := mk("notours789", old)
	// Matches only as a prefix, not os.MkdirTemp's exact shape (prefix plus
	// pure decimal suffix): must be left alone even though it is old.
	wrongShape := mk("bkn123-not-a-mkdirtemp-dir", old)

	referenced := mk("bkn1112223334", old)
	// A live process whose cmdline literally contains the directory path,
	// standing in for e.g. a daemon or Syncthing still using it. A
	// pure-builtin busy loop with the marker path in a trailing comment:
	// a leading "# path" would comment out the rest of the -c argument (the
	// loop itself), and a trailing external command risks the shell
	// tail-call-replacing itself (see isOurProcess's tests in
	// internal/syncthing), which would drop the "-c" argument from
	// /proc/<pid>/cmdline.
	holder := exec.Command("sh", "-c", "while :; do :; done # "+referenced)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Process.Kill(); holder.Wait() })
	// /proc/<pid>/cmdline can briefly read as empty right after a shell
	// starts; wait until it actually reports the marker.
	Eventually(t, 2*time.Second, "holder process visible in /proc", func() (bool, string) {
		return processCmdlineReferences(referenced), ""
	})

	sweepStaleTempDirs(root, time.Hour)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale unreferenced dir not swept: %v", err)
	}
	for _, want := range []string{fresh, unrelated, referenced, wrongShape} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("%s should not have been swept: %v", want, err)
		}
	}
}
