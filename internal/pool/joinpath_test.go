package pool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func TestFolderName(t *testing.T) {
	id := "abcdefghijklmnop"
	for in, want := range map[string]string{
		"projects": "projects", "a/b": "a_b", `a\b`: "a_b", ".hidden": "_hidden",
		".": "pool-" + id, "..": "pool-" + id,
		"Über Projekte": "Über Projekte", "": "pool-" + id,
	} {
		if got := folderName(in, id); got != want {
			t.Errorf("folderName(%q) = %q, want %q", in, got, want)
		}
	}
	long := folderName(strings.Repeat("ä", 40), id) // 80 bytes
	if len(long) > 64 || !strings.HasPrefix(strings.Repeat("ä", 40), long) {
		t.Errorf("long name cut badly: %q (%d bytes)", long, len(long))
	}
}

func TestJoinDefaultPath(t *testing.T) {
	e := newEnv(t, testDevice(1))
	_, code := newCode(t, testDevice(2))
	sum, err := e.m.JoinPool(context.Background(), code, "", "")
	noErr(t, err)
	want := filepath.Join(e.m.cfg.DefaultPoolDir, "projects")
	if sum.Path != want {
		t.Fatalf("path = %q, want %q", sum.Path, want)
	}
	if fi, err := os.Stat(e.m.cfg.DefaultPoolDir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("default dir: %v %v", fi, err)
	}
}

func TestJoinDefaultPathExistingEmptyOK(t *testing.T) {
	e := newEnv(t, testDevice(1))
	noErr(t, os.MkdirAll(filepath.Join(e.m.cfg.DefaultPoolDir, "projects"), 0o755))
	_, code := newCode(t, testDevice(2))
	if _, err := e.m.JoinPool(context.Background(), code, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestJoinDefaultPathNonEmptyRefused(t *testing.T) {
	e := newEnv(t, testDevice(1))
	dir := filepath.Join(e.m.cfg.DefaultPoolDir, "projects")
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, "x"), []byte("x"), 0o600))
	_, code := newCode(t, testDevice(2))
	_, err := e.m.JoinPool(context.Background(), code, "", "")
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "--path") {
		t.Fatalf("err = %v", err)
	}
	if len(e.store.Pools()) != 0 {
		t.Fatal("pool recorded despite refusal")
	}
}

func TestJoinDefaultPathUsesLocalName(t *testing.T) {
	e := newEnv(t, testDevice(1))
	_, code := newCode(t, testDevice(2))
	sum, err := e.m.JoinPool(context.Background(), code, "", "mine")
	noErr(t, err)
	if filepath.Base(sum.Path) != "mine" {
		t.Fatalf("path = %s", sum.Path)
	}
}

func TestJoinDefaultPathUnset(t *testing.T) {
	e := newEnv(t, testDevice(1))
	e.m.cfg.DefaultPoolDir = ""
	_, code := newCode(t, testDevice(2))
	if _, err := e.m.JoinPool(context.Background(), code, "", ""); model.KindOf(err) != model.KindUsage {
		t.Fatalf("err = %v", err)
	}
}
