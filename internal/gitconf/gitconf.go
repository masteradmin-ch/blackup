// Package gitconf reads and sets the two global Git settings that stop
// synced repositories from producing conflict copies of .git/index: Git
// otherwise rewrites the index whenever inode or ctime of a file differ from
// what it recorded, which they always do on another device.
package gitconf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

const (
	checkStat  = "core.checkStat"
	trustCTime = "core.trustctime"
	timeout    = 5 * time.Second
)

// Read returns the settings Git uses for this user outside of any repository
// (all global files, includes and the system's); without git Installed is
// false. It sees the daemon's environment, so a GIT_CONFIG_GLOBAL set only in
// a shell, and settings of a single repository, stay unnoticed.
func Read(ctx context.Context) (model.GitSettingsView, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return model.GitSettingsView{}, nil
	}
	v := model.GitSettingsView{Installed: true}
	var err error
	if v.CheckStat, err = get(ctx, checkStat); err != nil {
		return model.GitSettingsView{}, err
	}
	v.CheckStat = strings.ToLower(v.CheckStat) // Git ignores its case
	if v.TrustCTime, err = get(ctx, trustCTime, "--type=bool"); err != nil {
		return model.GitSettingsView{}, err
	}
	v.OK = v.CheckStat == "minimal" && v.TrustCTime == "false"
	return v, nil
}

// Apply sets both in the user's global config and reads them back. Nothing
// else in it changes. Once started it is not cancelled: both are set or an
// error is returned, and Git's lock file never stays behind.
func Apply(ctx context.Context) (model.GitSettingsView, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return model.GitSettingsView{}, model.Errorf(model.KindNotFound, "git is not installed on this device")
	}
	ctx = context.WithoutCancel(ctx) // run still has its own time limit
	for _, kv := range [][2]string{{checkStat, "minimal"}, {trustCTime, "false"}} {
		if _, err := run(ctx, "--global", "--replace-all", kv[0], kv[1]); err != nil {
			return model.GitSettingsView{}, err
		}
	}
	return Read(ctx)
}

// get returns the value of key, "" if it is not set.
func get(ctx context.Context, key string, opts ...string) (string, error) {
	out, err := run(ctx, append(opts, "--get", key)...)
	var xe *exec.ExitError
	if errors.As(err, &xe) && xe.ExitCode() == 1 { // not set
		return "", nil
	}
	return strings.TrimSuffix(out, "\n"), err // " minimal" is not minimal to Git
}

func run(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"config"}, args...)...)
	cmd.Dir = "/" // the daemon's folder may be gone, and no repository matters here
	// SIGTERM lets Git remove its lock file; WaitDelay ends it for good, also
	// if a child of a wrapper script keeps the pipes open.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second
	var out, msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &msg
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git config: %w: %s", err, strings.TrimSpace(msg.String()))
	}
	return out.String(), nil
}
