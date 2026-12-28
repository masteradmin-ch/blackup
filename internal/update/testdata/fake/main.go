// Fake is a blackup program for the tests of internal/update: a few bytes of
// JSON behind the binary say which version it is and how it behaves.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() { os.Exit(run()) }

func run() int {
	self, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return 9
	}
	const trailer = "\nblackup-fake:" // two parts would match in the program text too, so take the last
	var f struct{ Version, Mode string }
	if err := json.Unmarshal(self[bytes.LastIndex(self, []byte(trailer))+len(trailer):], &f); err != nil {
		return 9
	}
	home := os.Getenv("FAKE_HOME")
	switch {
	case len(os.Args) > 1 && os.Args[1] == "version":
		if f.Mode == "lying" {
			f.Version = "v9.9.9"
		}
		fmt.Printf("{\"version\":%q}\n", f.Version)
		return 0
	case len(os.Args) != 2 || os.Args[1] != "daemon":
		return 9
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	os.MkdirAll(filepath.Join(home, "state"), 0o700)
	lock, err := os.OpenFile(filepath.Join(home, "state", "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		fmt.Println("another daemon is running")
		return 1
	}
	defer lock.Close()
	fmt.Println("starting", f.Version)
	config := filepath.Join(home, "config.json")
	switch f.Mode {
	case "badconfig":
		os.WriteFile(config, []byte("new format"), 0o644)
		return 1
	case "exit":
		return 1
	case "hanging":
		time.Sleep(time.Minute)
		return 0
	case "silent":
		<-term
		return 0
	}
	if b, _ := os.ReadFile(config); string(b) == "new format" {
		return 1
	}
	sock := filepath.Join(home, "s")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		return 1
	}
	began := time.Now()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if f.Mode == "slow" && time.Since(began) < 1500*time.Millisecond {
				fmt.Fprintln(c, "starting")
			} else {
				fmt.Fprintln(c, f.Version)
			}
			c.Close()
		}
	}()
	<-term
	if f.Mode == "stubborn" {
		time.Sleep(time.Minute)
	}
	l.Close()
	return 0
}
