package notify

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/capped"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// The notify API (spec §6.4, §7.7): what api.NotifyService asks the daemon.

// channelNames are the channels in the order the API lists them.
var channelNames = []string{"ntfy", "mail", "kuma"}

func tp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func alarmView(a Alarm) model.AlarmView {
	return model.AlarmView{ID: a.ID, Key: a.Key, Severity: a.Severity, Title: a.Title, Text: a.Text, PoolID: a.PoolID,
		Raised: a.Raised, Acked: tp(a.Acked), Resolved: tp(a.Resolved), Since: tp(a.Since), Code: a.Code, Args: a.Args}
}

// kinds lists the events a channel gets; none configured means all.
func kinds(ks []Kind) []string {
	if len(ks) == 0 {
		ks = EventKinds
	}
	out := []string{}
	for _, k := range ks {
		out = append(out, string(k))
	}
	return out
}

// targets describe where each channel sends to, without its secrets: they
// only name the files that hold them.
func targets(cfg Config) map[string]string {
	n, m, k := cfg.Ntfy, cfg.Mail, cfg.Kuma
	t := map[string]string{"ntfy": n.URL + " (no topic yet)", "mail": "not set up", "kuma": "not set up"}
	if n.TopicFile != "" {
		t["ntfy"] = fmt.Sprintf("%s (topic in %s)", n.URL, n.TopicFile)
	}
	if m.Host != "" {
		addr := fmt.Sprintf("%s:%d", m.Host, m.Port)
		if m.User != "" {
			addr = m.User + "@" + addr
		}
		t["mail"] = fmt.Sprintf("%s (%s) → %s", addr, m.TLS, strings.Join(m.To, ","))
	}
	if k.PushURLFile != "" {
		t["kuma"] = "push URL in " + k.PushURLFile
	}
	return t
}

// targetCodes says which channels have no target yet, and why.
func targetCodes(cfg Config) map[string]string {
	c := map[string]string{}
	if cfg.Ntfy.TopicFile == "" {
		c["ntfy"] = model.TargetNoTopic
	}
	if cfg.Mail.Host == "" {
		c["mail"] = model.TargetNotSetUp
	}
	if cfg.Kuma.PushURLFile == "" {
		c["kuma"] = model.TargetNotSetUp
	}
	return c
}

// NotifyStatus lists the channels, the unresolved alarms and the settings,
// on a client with a hub also the hub's alarms (OnHub) or why they are
// missing (HubError). It also works while notify.json is broken
// (ConfigError says why).
func (s *Service) NotifyStatus(ctx context.Context) (model.NotifyStatusView, error) {
	v := s.status(ctx)
	var hub model.NotifyStatusView
	switch configured, err := s.askHub(ctx, model.RemoteRequest{Op: "alarms"}, &hub); {
	case !configured:
	case err != nil:
		v.HubError = err.Error()
	default:
		v.Alarms = append(v.Alarms, onHub(hub.Alarms)...)
	}
	return v, nil
}

// LocalAlarms are this device's active alarms (acknowledged ones too),
// without asking a hub; the watch summary uses them (NotifyStatus would ask
// the hub on every call).
func (s *Service) LocalAlarms() []model.AlarmView {
	out := []model.AlarmView{}
	for _, a := range s.center.Active() {
		out = append(out, alarmView(a))
	}
	return out
}

// status is NotifyStatus of this device alone.
func (s *Service) status(ctx context.Context) model.NotifyStatusView {
	cfg := s.snapshot()
	s.mu.Lock()
	problems, kst := maps.Clone(s.problems), s.kumaState
	s.mu.Unlock()
	states := map[string]ChannelState{"kuma": kst}
	for _, st := range s.out.States() {
		states[st.Name] = st
	}
	enabled := map[string]bool{"ntfy": cfg.Ntfy.Enabled, "mail": cfg.Mail.Enabled, "kuma": cfg.Kuma.Enabled}
	events := map[string][]string{"ntfy": kinds(cfg.Ntfy.Events), "mail": kinds(cfg.Mail.Events), "kuma": {"state"}}
	tgt := targets(cfg)
	v := model.NotifyStatusView{Channels: []model.ChannelView{}, Alarms: []model.AlarmView{}, AlarmAfterS: cfg.AlarmAfterS,
		DiskMinFreePct: cfg.DiskMinFreePct, RemindS: cfg.RemindS, Stale: []model.StaleView{}, TargetCodes: targetCodes(cfg)}
	if s.cfgErr != nil {
		v.ConfigError = s.cfgErr.Error()
	}
	for _, n := range channelNames {
		st := states[n]
		v.Channels = append(v.Channels, model.ChannelView{Name: n, Enabled: enabled[n], Events: events[n], Target: tgt[n],
			Problem: problems[n], LastOK: tp(st.LastOK), LastErrorAt: tp(st.LastErrorAt), LastError: st.LastError,
			Pending: st.Pending, Dropped: st.Dropped})
	}
	for _, a := range s.center.Active() {
		av := alarmView(a)
		av.LastCheck = tp(s.center.LastCheck(a.Key))
		v.Alarms = append(v.Alarms, av)
	}
	names := map[string]string{}
	if s.d.Devices != nil && len(cfg.Stale) > 0 {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		devs, err := s.d.Devices.DevicesSeen(cctx)
		cancel()
		if err == nil {
			for _, d := range devs {
				names[d.Device] = d.Name
			}
		}
	}
	for dev, sec := range cfg.Stale {
		v.Stale = append(v.Stale, model.StaleView{Device: dev, Name: names[dev], AfterS: sec})
	}
	slices.SortFunc(v.Stale, func(a, b model.StaleView) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Device, b.Device)
	})
	return v
}

// maxHubAnswer bounds what is read of a hub's answer about alarms.
const maxHubAnswer = 16 << 20

// hubTimeout bounds every alarm request to the hub (I3): `blackup status`
// must not wait long for a hub that is away.
const hubTimeout = 15 * time.Second

// askHub sends req to the hub, if there is one, and decodes its JSON answer
// into out. configured is false without a hub.
func (s *Service) askHub(ctx context.Context, req model.RemoteRequest, out any) (configured bool, err error) {
	if s.d.Hub == nil {
		return false, nil
	}
	buf := capped.New(maxHubAnswer)
	ctx, cancel := context.WithTimeout(ctx, hubTimeout)
	defer cancel()
	configured, err = s.d.Hub(ctx, req, buf)
	if !configured || err != nil {
		return configured, err
	}
	if err := json.Unmarshal(buf.Bytes(), out); err != nil {
		return true, fmt.Errorf("the hub answered nonsense: %v", err)
	}
	return true, nil
}

// hubAlarmID is what an alarm ID of a hub may look like. It is wider than
// what this version generates: another version may do it differently.
var hubAlarmID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// onHub marks the hub's alarms as such (F16). Alarms without a usable ID, or
// listed twice, are left out: the ID is what one acknowledges by.
func onHub(as []model.AlarmView) []model.AlarmView {
	out, seen := []model.AlarmView{}, map[string]bool{}
	for _, a := range as {
		if !hubAlarmID.MatchString(a.ID) || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		a.OnHub = true
		out = append(out, a)
	}
	return out
}

// NotifyHistory lists the alarms raised since then, resolved ones too,
// newest first; on a client with a hub also the hub's (F16). A hub that
// cannot be asked is a note (model.AddNote), the local alarms come all the
// same.
func (s *Service) NotifyHistory(ctx context.Context, since time.Time) ([]model.AlarmView, error) {
	out := []model.AlarmView{}
	for _, a := range s.center.History(since) {
		out = append(out, alarmView(a))
	}
	var hub []model.AlarmView
	switch configured, err := s.askHub(ctx, model.RemoteRequest{Op: "alarm-history", Since: since}, &hub); {
	case !configured:
	case err != nil:
		model.AddNote(ctx, "alarms of the hub not listed: "+err.Error())
	default:
		out = append(out, onHub(hub)...)
		slices.SortStableFunc(out, func(a, b model.AlarmView) int { return b.Raised.Compare(a.Raised) })
	}
	return out, nil
}

// NotifyAck marks one unresolved alarm (ID or a prefix of at least 4
// characters) or all of them as read. On a client with a hub, an ID that is
// not known here is acked on the hub, and all acks the hub's visible alarms
// too (F16); OnHub then says the hub acked any.
func (s *Service) NotifyAck(ctx context.Context, req model.NotifyAckRequest) (model.NotifyAckResult, error) {
	if req.All {
		n, err := s.center.AckAll()
		if err != nil {
			return model.NotifyAckResult{Acked: n}, err
		}
		var hub model.NotifyAckResult
		switch configured, err := s.askHub(ctx, model.RemoteRequest{Op: "ack", All: true}, &hub); {
		case !configured:
		case err != nil:
			model.AddNote(ctx, "alarms of the hub not marked as read: "+err.Error())
		default:
			return model.NotifyAckResult{Acked: n + hub.Acked, OnHub: hub.Acked > 0}, nil
		}
		return model.NotifyAckResult{Acked: n}, nil
	}
	if req.ID == "" {
		return model.NotifyAckResult{}, model.Errorf(model.KindUsage, "give an alarm id or all")
	}
	ok, err := s.center.Ack(req.ID)
	if err != nil {
		return model.NotifyAckResult{}, model.WithKind(model.KindUsage, err)
	}
	if ok {
		return model.NotifyAckResult{Acked: 1}, nil
	}
	if req.Local {
		return model.NotifyAckResult{}, model.Errorf(model.KindNotFound, "no alarm %q", req.ID)
	}
	var hub model.NotifyAckResult
	switch configured, err := s.askHub(ctx, model.RemoteRequest{Op: "ack", AlarmID: req.ID}, &hub); {
	case !configured:
	case err != nil:
		return model.NotifyAckResult{}, fmt.Errorf("no alarm %q on this device; %w", req.ID, err)
	default:
		hub.OnHub = true
		return hub, nil
	}
	return model.NotifyAckResult{}, model.Errorf(model.KindNotFound, "no alarm %q", req.ID)
}

// requestField is a CLI flag of `notify set` and the channels it belongs to.
type requestField struct {
	flag     string
	set      bool
	channels []string
}

// checkFields refuses fields that do not belong to req.Channel, so that a
// misplaced flag is not silently ignored. The messages name the CLI's flags
// and commands.
func checkFields(req model.NotifySetRequest) error {
	if req.Channel != "" && req.Channel != "stale" && !slices.Contains(channelNames, req.Channel) {
		return model.Errorf(model.KindUsage, "unknown channel %q (ntfy, mail, kuma)", req.Channel)
	}
	if req.Enabled != nil && !slices.Contains(channelNames, req.Channel) {
		return model.Errorf(model.KindUsage, "only ntfy, mail and kuma can be enabled or disabled")
	}
	if (req.Device != "" || req.StaleS != nil) && req.Channel != "stale" {
		return model.Errorf(model.KindUsage, "a device only applies to notify stale")
	}
	fields := []requestField{
		{"events", req.Events != nil, []string{"ntfy", "mail"}},
		{"url", req.URL != nil, []string{"ntfy"}},
		{"generate-topic", req.GenerateTopic, []string{"ntfy"}},
		{"topic-file", req.TopicFile != nil, []string{"ntfy"}},
		{"token-file", req.TokenFile != nil, []string{"ntfy"}},
		{"host", req.Host != nil, []string{"mail"}},
		{"port", req.Port != nil, []string{"mail"}},
		{"tls", req.TLS != nil, []string{"mail"}},
		{"user", req.User != nil, []string{"mail"}},
		{"password-file", req.PasswordFile != nil, []string{"mail"}},
		{"from", req.From != nil, []string{"mail"}},
		{"to", req.To != nil, []string{"mail"}},
		{"push-url-file", req.PushURLFile != nil, []string{"kuma"}},
		{"interval", req.IntervalS != nil, []string{"kuma"}},
		{"alarm-after", req.AlarmAfterS != nil, []string{""}},
		{"disk-min-free", req.DiskMinFreePct != nil, []string{""}},
		{"remind", req.RemindS != nil, []string{""}},
	}
	for _, f := range fields {
		if f.set && !slices.Contains(f.channels, req.Channel) {
			where := "channel " + req.Channel
			switch req.Channel {
			case "":
				where = "the general settings (give a channel: ntfy, mail or kuma)"
			case "stale":
				where = "notify stale"
			}
			return model.Errorf(model.KindUsage, "--%s does not apply to %s", f.flag, where)
		}
	}
	if req.GenerateTopic && req.TopicFile != nil {
		return model.Errorf(model.KindUsage, "--generate-topic and --topic-file exclude each other")
	}
	if req.Channel == "stale" && req.Device == "" {
		return model.Errorf(model.KindUsage, "give a device")
	}
	if req.Channel == "stale" && req.StaleS == nil {
		return model.Errorf(model.KindUsage, "give how long (0 switches the hint off)")
	}
	return nil
}

// secretFile checks a secret file the user names: an absolute path that
// only its owner can read. Its content is never kept.
func (s *Service) secretFile(p *string) error {
	if p == nil {
		return nil
	}
	if !filepath.IsAbs(*p) {
		return model.Errorf(model.KindUsage, "%q must be an absolute path", *p)
	}
	if _, err := s.d.ReadSecret(*p); err != nil {
		return model.WithKind(model.KindUsage, err)
	}
	return nil
}

// newTopic is "blackup-" and 24 base32 characters (15 random bytes).
func newTopic() (string, error) {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "blackup-" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)), nil
}

func (s *Service) topicPath() string { return filepath.Join(s.d.Dir, "ntfy-topic") }

// NotifySet changes one part of the settings (see model.NotifySetRequest),
// saves notify.json and applies it. While notify.json is broken it refuses
// every change, so the file is never overwritten before the user fixed it.
func (s *Service) NotifySet(ctx context.Context, req model.NotifySetRequest) (model.NotifySetResult, error) {
	if s.cfgErr != nil {
		return model.NotifySetResult{}, s.cfgErr
	}
	if err := checkFields(req); err != nil {
		return model.NotifySetResult{}, err
	}
	var dev string
	if req.Channel == "stale" {
		var err error
		if dev, err = s.resolveDevice(ctx, req.Device); err != nil {
			return model.NotifySetResult{}, err
		}
	}
	for _, p := range []*string{req.TopicFile, req.TokenFile, req.PasswordFile, req.PushURLFile} {
		if err := s.secretFile(p); err != nil {
			return model.NotifySetResult{}, err
		}
	}
	if req.PushURLFile != nil {
		u, err := s.d.ReadSecret(*req.PushURLFile)
		if err == nil {
			err = CheckPushURL(string(u))
		}
		if err != nil {
			return model.NotifySetResult{}, model.WithKind(model.KindUsage, err)
		}
	}
	var events []Kind
	if req.Events != nil {
		var err error
		if events, err = ParseKinds(req.Events); err != nil {
			return model.NotifySetResult{}, model.WithKind(model.KindUsage, err)
		}
	}
	topic, err := s.set(req, dev, events)
	if err != nil {
		return model.NotifySetResult{}, err
	}
	// the settings changed here; no need to ask the hub (M6)
	return model.NotifySetResult{Topic: topic, Status: s.status(ctx)}, nil
}

// set applies the checked request under ctl: read, change, validate, save,
// apply. A generated topic is written only once the change is valid.
func (s *Service) set(req model.NotifySetRequest, dev string, events []Kind) (string, error) {
	s.ctl.Lock()
	defer s.ctl.Unlock()
	cfg := s.snapshot()
	cfg.Stale = maps.Clone(cfg.Stale)
	if cfg.Stale == nil {
		cfg.Stale = map[string]int{}
	}
	str := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	num := func(dst *int, src *int) {
		if src != nil {
			*dst = *src
		}
	}
	on := func(dst *bool) {
		if req.Enabled != nil {
			*dst = *req.Enabled
		}
	}
	var topic string
	switch req.Channel {
	case "ntfy":
		n := &cfg.Ntfy
		str(&n.URL, req.URL)
		str(&n.TopicFile, req.TopicFile)
		str(&n.TokenFile, req.TokenFile)
		if req.GenerateTopic {
			var err error
			if topic, err = newTopic(); err != nil {
				return "", err
			}
			n.TopicFile = s.topicPath()
		}
		if events != nil {
			n.Events = events
		}
		on(&n.Enabled)
	case "mail":
		m := &cfg.Mail
		str(&m.Host, req.Host)
		num(&m.Port, req.Port)
		str(&m.TLS, req.TLS)
		str(&m.User, req.User)
		str(&m.PasswordFile, req.PasswordFile)
		str(&m.From, req.From)
		if req.To != nil {
			m.To = slices.Clone(req.To)
		}
		if events != nil {
			m.Events = events
		}
		on(&m.Enabled)
	case "kuma":
		k := &cfg.Kuma
		str(&k.PushURLFile, req.PushURLFile)
		num(&k.IntervalS, req.IntervalS)
		on(&k.Enabled)
	case "":
		num(&cfg.AlarmAfterS, req.AlarmAfterS)
		num(&cfg.DiskMinFreePct, req.DiskMinFreePct)
		num(&cfg.RemindS, req.RemindS)
	case "stale":
		if *req.StaleS == 0 {
			delete(cfg.Stale, dev)
		} else {
			cfg.Stale[dev] = *req.StaleS
		}
	}
	if err := cfg.Validate(); err != nil {
		return "", model.WithKind(model.KindUsage, err)
	}
	// A new topic is staged and only replaces the topic file once
	// notify.json is saved: if saving fails, the old config may still point
	// at the topic file, which must keep the topic the user subscribed to.
	staged := s.topicPath() + ".new"
	if topic != "" {
		if err := fsutil.WriteFileAtomic(staged, []byte(topic+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	if err := cfg.Save(s.configPath()); err != nil {
		if topic != "" {
			os.Remove(staged)
		}
		return "", err
	}
	if topic != "" {
		if err := os.Rename(staged, s.topicPath()); err != nil {
			os.Remove(staged)
			return "", err
		}
	}
	s.applyLocked(cfg)
	return topic, nil
}

// resolveDevice finds a device by exact name or an ID prefix of at least 4
// characters, among the members of this device's pools and the devices
// that already have a "not seen" hint (so one that left can be switched off).
func (s *Service) resolveDevice(ctx context.Context, ref string) (string, error) {
	named := map[string]string{} // device ID -> name ("" if unknown)
	for dev := range s.snapshot().Stale {
		named[dev] = ""
	}
	if _, ok := named[ref]; ok {
		return ref, nil // a hint already set: no device list needed (it may fail)
	}
	if s.d.Devices != nil {
		cctx, cancel := context.WithTimeout(ctx, checkTimeout)
		devs, err := s.d.Devices.DevicesSeen(cctx)
		cancel()
		if err != nil {
			return "", err
		}
		for _, d := range devs {
			named[d.Device] = d.Name
		}
	}
	if _, ok := named[ref]; ok {
		return ref, nil
	}
	var byName, hits []string
	for _, dev := range sortedKeys(named) {
		if named[dev] == ref {
			byName = append(byName, dev)
		}
		if len(ref) >= 4 && strings.HasPrefix(dev, ref) {
			hits = append(hits, dev)
		}
	}
	if len(byName) > 0 {
		hits = byName // a name wins over an ID prefix
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return "", model.Errorf(model.KindNotFound, "no device %q in your pools", ref)
	}
	return "", model.Errorf(model.KindUsage, "device %q is ambiguous", ref)
}

// NotifyTest sends a test message straight to each channel (channel "": all
// enabled ones), outside the outbox, and reports per channel. Kuma gets the
// current state.
func (s *Service) NotifyTest(ctx context.Context, channel string) ([]model.ChannelTestResult, error) {
	if s.cfgErr != nil {
		return nil, s.cfgErr
	}
	names := channelNames
	if channel != "" {
		if !slices.Contains(channelNames, channel) {
			return nil, model.Errorf(model.KindUsage, "unknown channel %q (ntfy, mail, kuma)", channel)
		}
		names = []string{channel}
	}
	cfg := s.snapshot()
	enabled := map[string]bool{"ntfy": cfg.Ntfy.Enabled, "mail": cfg.Mail.Enabled, "kuma": cfg.Kuma.Enabled}
	routes, _, problems := Build(cfg, s.d.ReadSecret, s.d.HTTP, s.d.MailTLS)
	host, _ := os.Hostname()
	out := []model.ChannelTestResult{}
	for _, n := range names {
		if !enabled[n] {
			if channel != "" {
				out = append(out, model.ChannelTestResult{Channel: n, Error: "disabled"})
			}
			continue
		}
		if p := problems[n]; p != "" {
			out = append(out, model.ChannelTestResult{Channel: n, Error: p})
			continue
		}
		var err error
		if n == "kuma" {
			err = s.pushKuma(ctx, true)
		} else {
			for _, r := range routes {
				if r.Channel.Name() == n {
					sctx, cancel := context.WithTimeout(ctx, sendTimeout)
					err = r.Channel.Send(sctx, Message{Kind: KindTest, Title: "blackup test message",
						Text: fmt.Sprintf("If you read this, %s notifications from %s work.", n, host), At: s.d.Now()})
					cancel()
				}
			}
		}
		r := model.ChannelTestResult{Channel: n, OK: err == nil}
		if err != nil {
			r.Error = err.Error()
		}
		out = append(out, r)
	}
	return out, nil
}
