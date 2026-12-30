package update

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestKillChild is no test of its own: TestRunKilledAnywhere runs it as the
// process that updates and is killed.
func TestKillChild(t *testing.T) {
	home := os.Getenv("KILL_TEST_HOME")
	if home == "" {
		t.Skip("only for TestRunKilledAnywhere")
	}
	o := bedOptions(home, os.Getenv("KILL_TEST_URL"))
	o.env = []string{"FAKE_HOME=" + home}
	if os.Getenv("KILL_TEST_UNIT") != "" {
		o.Systemd, o.systemctlBin = true, home+"/tools/systemctl"
	}
	out, err := exec.Command(o.Target.Bin(), "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	o.Current = strings.Split(string(out), `"`)[3]
	_, err = Run(context.Background(), o, func(s Step) { fmt.Println(s.Step, s.Text) })
	fmt.Println("end:", err)
}

// Killed at any moment, the next update brings everything in order: the right
// version, unit and config, and exactly one daemon. BLACKUP_KILL_TEST=1m runs
// it for longer.
func TestRunKilledAnywhere(t *testing.T) {
	d, err := time.ParseDuration(os.Getenv("BLACKUP_KILL_TEST"))
	if err != nil {
		d = 3 * time.Second
	}
	var wg sync.WaitGroup
	slots := make(chan bool, 6)
	n := 0
	for end := time.Now().Add(d); time.Now().Before(end); n++ {
		slots <- true
		wg.Add(1)
		next, want := v2, "v2.0.0"
		if n%2 == 0 {
			next.Mode, want = "badconfig", "v1.0.0"
		}
		go func(unit bool) {
			defer func() { <-slots; wg.Done() }()
			b := newBed(t, v1, next)
			env := append(os.Environ(), "KILL_TEST_HOME="+b.home, "KILL_TEST_URL="+strings.TrimSuffix(b.o.Source.APIURL, "/latest"))
			if unit {
				b.fakeUnitIn()
				env = append(env, "KILL_TEST_UNIT=1")
				if out, err := exec.Command(b.o.systemctlBin, "--user", "start", unitName).CombinedOutput(); err != nil {
					t.Errorf("start: %v %s", err, out)
					return
				}
				for b.o.Socket() == "" {
					time.Sleep(10 * time.Millisecond)
				}
			} else {
				b.startOld(b.o.Target.Bin())
			}
			var log strings.Builder
			update := func(kill time.Duration) {
				c := exec.Command(os.Args[0], "-test.run", "^TestKillChild$")
				c.Env, c.Stdout, c.Stderr = env, &log, &log
				if err := c.Start(); err != nil {
					t.Error(err)
					return
				}
				if kill > 0 {
					time.AfterFunc(kill, func() { c.Process.Kill() })
				}
				c.Wait()
				log.WriteString("--\n")
			}
			for range 1 + rand.Intn(3) {
				update(time.Duration(50+rand.Intn(900)) * time.Millisecond)
			}
			update(0)
			got, err := b.o.Status(context.Background())
			files := b.files()
			if got != want || len(b.pids()) != 1 || !strings.Contains(files["bin/blackup"], want) || files["config.json"] != "-rw-r----- old format" {
				t.Errorf("unit %v, want %s: %q %v, daemons %v, config %q\n%s", unit, want, got, err, b.pids(), files["config.json"], &log)
			}
		}(n%4 < 2)
	}
	wg.Wait()
	t.Logf("%d updates", n)
}
