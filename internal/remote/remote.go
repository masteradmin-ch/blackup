// Package remote is the ssh protocol between a client and its hub (Phase-3
// spec §7a.6): the client encodes one request as the ssh command; the hub's
// authorized_keys forces `blackup remote-serve --device <id>`, which decodes
// it from SSH_ORIGINAL_COMMAND, checks it and hands it to the daemon's
// Server. Nothing the client sends is ever run or interpreted by a shell.
package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

const (
	Prefix   = "blackup-remote-v1 "
	maxCmd   = 64 * 1024
	maxPaths = 1000
	// maxMsg bounds an error text from the hub (it is untrusted).
	maxMsg = 300
)

var (
	alarmRE = regexp.MustCompile(`^[0-9a-f]{4,16}$`)
	// archiveRE: borg.ArchiveName maps a pool name to [A-Za-z0-9._-], so a
	// name may start with . _ or - (".dotfiles", "Ärzte" -> "_rzte-…"). It
	// reaches borg only inside one argument "<repo>::<name>", and the repo
	// (borg.Target.Repo) always starts with "/" or "ssh://", so the argument
	// can never be an option. Keep that prefix when changing the argv.
	archiveRE = regexp.MustCompile(`^[A-Za-z0-9._-][A-Za-z0-9._:+-]{0,199}$`)
	// revisionRE is what catalogue.Revision gives.
	revisionRE = regexp.MustCompile(`^[0-9a-f]{16}$`)
	deviceRE   = regexp.MustCompile(`^[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$`)
)

// fields are the request fields each operation takes; every other one must
// be unset.
var fields = map[string][]string{
	"versions":      {"pool", "path"},
	"catalogue":     {"pool", "revision"},
	"export":        {"pool", "paths", "version"},
	"alarms":        {},
	"alarm-history": {"since"},
	"ack":           {"alarm_id", "all"},
	"backup-info":   {},
	"info":          {},
	"backup-set":    {"pool", "patch"},
}

func refuse(format string, a ...any) error { return model.Errorf(model.KindUsage, format, a...) }

// ValidDevice reports a Syncthing device ID in its canonical form.
func ValidDevice(id string) bool { return deviceRE.MatchString(id) }

// cleanPath accepts a pool-relative path only in the form CleanRel gives it
// ("" is the pool root).
func cleanPath(p string) error {
	if strings.ContainsRune(p, 0) {
		return refuse("invalid path")
	}
	c, err := versions.CleanRel(p)
	if err != nil {
		return refuse("path %q: %v", p, err)
	}
	if c != p {
		return refuse("path %q is not in clean form (%q)", p, c)
	}
	return nil
}

func checkVersion(v string) error {
	if rest, ok := strings.CutPrefix(v, model.SourceHub+":"); ok {
		if rest == "" {
			return refuse("invalid version %q", v)
		}
		return cleanPath(rest)
	}
	if rest, ok := strings.CutPrefix(v, model.SourceBackup+":"); ok && archiveRE.MatchString(rest) && !strings.Contains(rest, "::") && rest != "." && rest != ".." {
		return nil
	}
	return refuse("export needs a hub: or backup: version")
}

// Validate refuses every request that is not one of the few allowed,
// well-formed ones (all errors are model.KindUsage).
func Validate(req model.RemoteRequest) error {
	allowed, ok := fields[req.Op]
	if !ok {
		return refuse("operation %q is not allowed", req.Op)
	}
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"pool", req.Pool != ""}, {"path", req.Path != ""}, {"paths", req.Paths != nil}, {"version", req.Version != ""},
		{"at", req.At != nil}, {"alarm_id", req.AlarmID != ""}, {"all", req.All}, {"since", !req.Since.IsZero()},
		{"patch", req.Patch != nil}, {"revision", req.Revision != ""},
	} {
		if f.set && !slices.Contains(allowed, f.name) {
			return refuse("%s does not take %s", req.Op, f.name)
		}
	}
	switch req.Op {
	case "versions":
		if !backup.ValidPoolID(req.Pool) {
			return refuse("invalid pool id")
		}
		return cleanPath(req.Path)
	case "catalogue":
		if !backup.ValidPoolID(req.Pool) {
			return refuse("invalid pool id")
		}
		if req.Revision != "" && !revisionRE.MatchString(req.Revision) {
			return refuse("invalid revision")
		}
	case "export":
		if !backup.ValidPoolID(req.Pool) {
			return refuse("invalid pool id")
		}
		switch {
		case len(req.Paths) == 0:
			return refuse("export needs at least one path")
		case len(req.Paths) > maxPaths:
			return refuse("too many paths")
		}
		for _, p := range req.Paths {
			if err := cleanPath(p); err != nil {
				return err
			}
			if p == "" && len(req.Paths) > 1 {
				return refuse("the pool root must be the only path")
			}
		}
		return checkVersion(req.Version)
	case "backup-set":
		if !backup.ValidPoolID(req.Pool) {
			return refuse("invalid pool id")
		}
		if req.Patch == nil || *req.Patch == (model.BackupSettingsPatch{}) {
			return refuse("backup-set needs at least one setting")
		}
	case "ack":
		if req.All == (req.AlarmID != "") {
			return refuse("ack needs an alarm id or all")
		}
		if !req.All && !alarmRE.MatchString(req.AlarmID) {
			return refuse("invalid alarm id")
		}
	}
	return nil
}

// Encode turns a request into the ssh command: Prefix and base64url JSON,
// so it holds no character a shell would interpret.
func Encode(req model.RemoteRequest) (string, error) {
	if err := Validate(req); err != nil {
		return "", err
	}
	b, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	s := Prefix + base64.RawURLEncoding.EncodeToString(b)
	if len(s) > maxCmd {
		return "", refuse("request too large")
	}
	return s, nil
}

// Decode turns SSH_ORIGINAL_COMMAND into a request and refuses everything
// that is not one of the few allowed, well-formed requests.
func Decode(cmd string) (model.RemoteRequest, error) {
	var req model.RemoteRequest
	if len(cmd) > maxCmd {
		return req, refuse("request too large")
	}
	rest, ok := strings.CutPrefix(cmd, Prefix)
	if !ok {
		return req, refuse("this key may only be used by blackup")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(rest)
	if err != nil {
		return req, refuse("malformed request")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return model.RemoteRequest{}, refuse("malformed request: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return model.RemoteRequest{}, refuse("malformed request: data after the request")
	}
	if err := Validate(req); err != nil {
		return model.RemoteRequest{}, err
	}
	return req, nil
}

// Client calls the hub with the restore key.
type Client struct {
	SSH    string // ssh binary ("": ssh)
	Target string // host, user@host or an ssh config alias
	Key    string // private restore key
}

// Call runs one request on the hub and copies its answer to w. ssh's own
// failures (exit 255, ssh missing) and a ctx that ends first wrap
// model.ErrHubUnreachable ("hub not reachable: …"); a refusal or error of
// the hub is "hub: <its last stderr line>". If w fails, ssh is stopped and
// the write error returned (wrapped). ssh gives up connecting after 5 s and
// on a connection that stays silent for 45 s (ServerAlive), also during a
// long export; callers bound JSON requests with a ctx deadline.
func (c *Client) Call(ctx context.Context, req model.RemoteRequest, w io.Writer) error {
	cmdline, err := Encode(req)
	if err != nil {
		return err
	}
	if c.Target == "" || strings.HasPrefix(c.Target, "-") {
		return refuse("invalid hub target %q", c.Target)
	}
	ssh := c.SSH
	if ssh == "" {
		ssh = "ssh"
	}
	cmd := exec.CommandContext(ctx, ssh, "-i", c.Key, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"-T", c.Target, cmdline)
	stderr := &tail{max: 4096}
	cmd.Stderr = stderr
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: %s", model.ErrHubUnreachable, clean(err.Error()))
	}
	_, cerr := io.Copy(w, out)
	if cerr != nil {
		_ = cmd.Process.Kill() // nobody reads any more: ssh must not block on a full pipe
	}
	werr := cmd.Wait()
	switch {
	case cerr != nil:
		return fmt.Errorf("receiving from the hub: %w", cerr)
	case werr == nil:
		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("%w: no answer in time (%w)", model.ErrHubUnreachable, ctx.Err())
	}
	msg := clean(strings.TrimPrefix(lastLine(stderr.String()), "error: "))
	if msg == "" {
		msg = werr.Error()
	}
	var ee *exec.ExitError
	if errors.As(werr, &ee) && ee.ExitCode() == 255 {
		return fmt.Errorf("%w: %s", model.ErrHubUnreachable, msg)
	}
	if errors.As(werr, &ee) && ee.ExitCode() == 2 {
		// remote-serve refused (not a member, unknown version, busy): a
		// usage error here too, not an internal one; a refusal with a code
		// keeps it (Phase-4 spec §4.3 rule 5)
		if m := codeRE.FindStringSubmatch(msg); m != nil {
			return model.ErrorWithCode(model.KindUsage, codeFromWire(m[1]), "hub: %s", m[2])
		}
		return model.Errorf(model.KindUsage, "hub: %s", msg)
	}
	return errors.New("hub: " + msg)
}

// codeRE is the code a hub puts in front of a refusal ("[code] text").
var codeRE = regexp.MustCompile(`^\[([a-z][a-z_]{0,39})\] (.*)$`)

// Refusal is the text in which a hub sends a refusal with its code. A side that
// is older than a code shows the text alone, but it reads only codes that
// codeRE takes; the one with a hyphen goes with an underscore.
func Refusal(code, msg string) string {
	if code == "" {
		return msg
	}
	return "[" + strings.ReplaceAll(code, "-", "_") + "] " + msg
}

func codeFromWire(code string) string {
	if code == strings.ReplaceAll(model.CodeStateGone, "-", "_") {
		return model.CodeStateGone
	}
	return code
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

// clean makes untrusted text safe to show: one line, printable, bounded.
func clean(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == maxMsg {
			b.WriteString("…")
			break
		}
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// tail keeps the last max bytes written to it.
type tail struct {
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.buf) }
