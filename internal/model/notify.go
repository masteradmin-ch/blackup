package model

import "time"

const (
	SeverityAlarm = "alarm"
	SeverityHint  = "hint"
)

// AlarmCondition is a problem a checker currently sees; notify turns it
// into an alarm (Phase-3 spec §6.4). Since is when the problem began, if
// the checker knows it (e.g. the first failed backup); it is kept apart from
// Text so every reader shows it in its own time zone (G13).
type AlarmCondition struct {
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	PoolID   string    `json:"pool_id,omitempty"`
	Since    time.Time `json:"since,omitzero" tstype:",optional"`
}

// AlarmView is one alarm as the API shows it (spec §6.4). LastCheck is when
// its checker last reported (unset: not since the daemon started). OnHub
// marks an alarm of the hub that a client lists next to its own (F16).
// Since is when the problem began (AlarmCondition.Since); unset when the
// checker does not know it or the daemon predates it (an older daemon may
// still name the start in Text).
type AlarmView struct {
	ID        string     `json:"id"`
	Key       string     `json:"key"`
	Severity  string     `json:"severity"`
	Title     string     `json:"title"`
	Text      string     `json:"text"`
	PoolID    string     `json:"pool_id,omitempty"`
	Raised    time.Time  `json:"raised"`
	Acked     *time.Time `json:"acked,omitempty"`
	Resolved  *time.Time `json:"resolved,omitempty"`
	LastCheck *time.Time `json:"last_check,omitempty"`
	OnHub     bool       `json:"on_hub,omitempty"`
	Since     *time.Time `json:"since,omitempty"`
}

// ChannelView is a notification channel without its secrets: Target names
// the files that hold them.
type ChannelView struct {
	Name        string     `json:"name"`
	Enabled     bool       `json:"enabled"`
	Events      []string   `json:"events"`
	Target      string     `json:"target"`
	Problem     string     `json:"problem,omitempty"` // enabled but unusable (e.g. secret file unreadable)
	LastOK      *time.Time `json:"last_ok,omitempty"`
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	Pending     int        `json:"pending"`
	Dropped     int        `json:"dropped"`
}

// StaleView is a "not seen for" hint setting of one device.
type StaleView struct {
	Device string `json:"device"`
	Name   string `json:"name"`
	AfterS int    `json:"after_s"`
}

// NotifyStatusView is `blackup notify status`. ConfigError is set while
// notify.json cannot be loaded (all channels off, settings refused). On a
// client that asks a hub, the hub's alarms are in Alarms (OnHub) and
// HubError says why the hub could not be asked.
type NotifyStatusView struct {
	Channels       []ChannelView `json:"channels"`
	Alarms         []AlarmView   `json:"alarms"`
	AlarmAfterS    int           `json:"alarm_after_s"`
	DiskMinFreePct int           `json:"disk_min_free_pct"`
	RemindS        int           `json:"remind_s"`
	Stale          []StaleView   `json:"stale"`
	ConfigError    string        `json:"config_error,omitempty"`
	HubError       string        `json:"hub_error,omitempty"`
}

type NotifyAckRequest struct {
	ID  string `json:"id,omitempty"`
	All bool   `json:"all,omitempty"`
	// Local: only this device's alarms, never forwarded to its hub (a hub
	// serving a client's ack); in-process only, never on the wire.
	Local bool `json:"-"`
}

type NotifyAckResult struct {
	Acked int  `json:"acked"`
	OnHub bool `json:"on_hub,omitempty"`
}

// NotifySetRequest changes one part of the notification settings. Channel
// is "ntfy", "mail", "kuma", "stale" (Device, StaleS; 0 = off) or "" (the
// general AlarmAfterS, DiskMinFreePct, RemindS). Unset fields stay as they
// are; the *File fields are absolute paths of 0600 files holding a secret.
type NotifySetRequest struct {
	Channel        string   `json:"channel,omitempty"`
	Enabled        *bool    `json:"enabled,omitempty"`
	URL            *string  `json:"url,omitempty"`
	GenerateTopic  bool     `json:"generate_topic,omitempty"`
	TopicFile      *string  `json:"topic_file,omitempty"`
	TokenFile      *string  `json:"token_file,omitempty"`
	Host           *string  `json:"host,omitempty"`
	Port           *int     `json:"port,omitempty"`
	TLS            *string  `json:"tls,omitempty"`
	User           *string  `json:"user,omitempty"`
	PasswordFile   *string  `json:"password_file,omitempty"`
	From           *string  `json:"from,omitempty"`
	To             []string `json:"to,omitempty"`
	Events         []string `json:"events,omitempty"`
	PushURLFile    *string  `json:"push_url_file,omitempty"`
	IntervalS      *int     `json:"interval_s,omitempty"`
	AlarmAfterS    *int     `json:"alarm_after_s,omitempty"`
	DiskMinFreePct *int     `json:"disk_min_free_pct,omitempty"`
	RemindS        *int     `json:"remind_s,omitempty"`
	Device         string   `json:"device,omitempty"`
	StaleS         *int     `json:"stale_s,omitempty"`
}

// NotifySetResult carries a generated ntfy topic exactly once (only in the
// answer to the request that generated it).
type NotifySetResult struct {
	Topic  string           `json:"topic,omitempty"`
	Status NotifyStatusView `json:"status"`
}

type ChannelTestResult struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}
