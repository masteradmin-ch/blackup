package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Target is an installation as scripts/install.sh makes it.
type Target struct {
	BinDir  string // blackup, blackup-gui
	DataDir string // menu entry and icon
	UnitDir string // systemd user unit
	// StateDir is blackup's state folder; the update works in its update/.
	StateDir string
	GUI      bool // the GUI is installed and updated too
	// Unit: the systemd unit is rewritten. Locate leaves it false; the
	// caller sets it if the user has one that is not masked.
	Unit bool
}

// Env is what Locate needs to know about the user's environment.
type Env struct {
	Getenv   func(string) string
	Home     string // the user's home folder
	StateDir string
}

const (
	binName  = "blackup"
	guiName  = "blackup-gui"
	unitName = "blackup.service"
)

// Bin is the installed program.
func (t Target) Bin() string { return filepath.Join(t.BinDir, binName) }

func (t Target) updateDir() string { return filepath.Join(t.StateDir, "update") }

// Locate finds the installation that the program exe belongs to. It refuses
// everything install.sh did not put there: a package, a build in a checkout,
// a copy. A test instance (BLACKUP_HOME) needs BLACKUP_UPDATE_PREFIX, so that
// it can never replace the real installation.
func Locate(exe string, env Env) (Target, error) {
	t := Target{StateDir: env.StateDir}
	abs := func(key, def string) string {
		if v := env.Getenv(key); filepath.IsAbs(v) {
			return v
		}
		return def
	}
	if env.Getenv("BLACKUP_HOME") != "" {
		prefix := env.Getenv("BLACKUP_UPDATE_PREFIX")
		if !filepath.IsAbs(prefix) {
			return Target{}, errors.New("this is a separate instance (BLACKUP_HOME is set), it is not updated")
		}
		t.BinDir, t.DataDir = filepath.Join(prefix, "bin"), filepath.Join(prefix, "share")
		t.UnitDir = filepath.Join(prefix, "systemd")
		real := filepath.Join(env.Home, ".local", "bin")
		if a, err := os.Stat(t.BinDir); err == nil {
			if b, err := os.Stat(real); err == nil && os.SameFile(a, b) {
				return Target{}, fmt.Errorf("BLACKUP_UPDATE_PREFIX must not be the real installation (%s)", real)
			}
		}
	} else {
		t.BinDir = filepath.Join(env.Home, ".local", "bin")
		t.DataDir = abs("XDG_DATA_HOME", filepath.Join(env.Home, ".local", "share"))
		t.UnitDir = filepath.Join(abs("XDG_CONFIG_HOME", filepath.Join(env.Home, ".config")), "systemd", "user")
	}
	if !sameFile(exe, t.Bin()) {
		return Target{}, fmt.Errorf("this program is %s, not %s: update it the way it was installed", exe, t.Bin())
	}
	if _, err := os.Lstat(filepath.Join(t.BinDir, guiName)); err == nil {
		t.GUI = true
	}
	dirs := []string{t.BinDir, t.StateDir}
	if t.GUI {
		dirs = append(dirs, t.DataDir)
	}
	for _, d := range append(dirs, t.UnitDir) {
		// they end up in the unit and the menu entry, like in install.sh
		if strings.ContainsAny(d, " \t\r\n\v\f\\&|%\"") {
			return Target{}, fmt.Errorf("the folder name %q has a character that cannot be used here", d)
		}
	}
	for _, d := range dirs {
		if err := writable(d); err != nil {
			return Target{}, err
		}
	}
	return t, nil
}

// sameFile: both are one regular file, and bin itself is no symlink (which
// would point to a file someone else maintains).
func sameFile(exe, bin string) bool {
	b, err := os.Lstat(bin)
	if err != nil || !b.Mode().IsRegular() {
		return false
	}
	e, err := os.Stat(exe)
	return err == nil && os.SameFile(e, b)
}

// writable checks dir, or the closest folder above it that exists.
func writable(dir string) error {
	const wOK, xOK = 2, 1
	for d := dir; ; d = filepath.Dir(d) {
		err := syscall.Access(d, wOK|xOK)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) || d == filepath.Dir(d) {
			return fmt.Errorf("cannot write to %s: %w", d, err)
		}
	}
}

// ManagedBy names what updates this installation instead of `blackup update`:
// the content of the file that the hub's setup script leaves next to
// config.json. "" without it. It is no setting in config.json because older
// versions refuse unknown settings.
func ManagedBy(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		return "another program (" + path + " cannot be read)"
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if line == "" {
		return "another program (see " + path + ")"
	}
	return line
}
