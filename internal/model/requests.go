package model

import "time"

// Request and small answer bodies of the local API. They used to be private
// to internal/api; they live here so that the GUI's TypeScript types are
// generated from them (Phase-4 spec §4.4). JSON names are unchanged.

type CreatePoolRequest struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Software leaves the build folders of software projects out, too. From API
	// level 7 on; daemons before that refuse the field, so it is sent only when set.
	Software bool `json:"software,omitempty"`
}

type JoinRequest struct {
	Code string `json:"code"`
	Path string `json:"path"`
	Name string `json:"name"`
}

type RemoveMemberRequest struct {
	Device string `json:"device"`
}

type DeviceNameRequest struct {
	Name string `json:"name"`
}

type DeviceAddressesRequest struct {
	Addresses []string `json:"addresses"`
}

// IgnorePatterns is both the request and the answer of the ignore routes.
type IgnorePatterns struct {
	Patterns []string `json:"patterns"`
}

type InviteView struct {
	Code string `json:"code"`
}

// GitSettingsView holds the two global Git settings that synced repositories
// need on every device; a value is empty when it is not set.
type GitSettingsView struct {
	Installed  bool   `json:"installed"` // git exists on this device
	CheckStat  string `json:"check_stat"`
	TrustCTime string `json:"trust_ctime"`
	OK         bool   `json:"ok"` // both are as they should be
}

// ConflictSide is what is known about one side of a conflict (from a stat).
type ConflictSide struct {
	Exists bool      `json:"exists"`
	Size   int64     `json:"size"`
	MTime  time.Time `json:"mtime"`
}

// ConflictItem describes one conflict copy and the file it conflicts with.
type ConflictItem struct {
	Path        string `json:"path"` // the copy, relative, slash-separated
	CurrentPath string `json:"current_path"`
	// Origin is misleading: it names the device in the copy's file name,
	// which is the one whose version won and is in use, not the author of
	// the copy. Kept for old clients only; show InUseBy instead.
	Origin string `json:"origin"`
	// InUseBy names the member that made the version in use. Empty when
	// that is not certain, e.g. because the file changed since the conflict.
	InUseBy string       `json:"in_use_by,omitempty"`
	Copy    ConflictSide `json:"copy"`
	Current ConflictSide `json:"current"`
	Regular bool         `json:"regular"` // the copy is a regular file
	// Git is "index" for a .git/index, "internal" for any other file at or
	// below a .git, and empty for all other files.
	Git string `json:"git,omitempty"`
}

// ConflictsView lists conflict copies. Files is kept for older clients.
type ConflictsView struct {
	Files []string       `json:"files"`
	Items []ConflictItem `json:"items"`
	// FileCount is the number of files the copies belong to (API level 4).
	FileCount int `json:"file_count"`
	// KeepVersionsS is how long the pool keeps a version that a resolve
	// discards, in seconds; 0: .stversions is never cleaned up.
	KeepVersionsS int `json:"keep_versions_s"`
}

// ConflictCount is the number of conflict copies and of the files they
// belong to.
type ConflictCount struct {
	Copies int `json:"copies"`
	Files  int `json:"files"`
}

// DiffLine is one line of a unified diff. Op is " ", "+", "-", "@" or "\\"
// (a single backslash); a "@" line carries the hunk header ("@@ -l,n +l,n @@")
// as Text, a "\\" line the marker " No newline at end of file" that follows
// the line it concerns.
type DiffLine struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

// ConflictDiffView is the answer for one conflict: Text is false when the
// sides are binary or too big to diff (Lines is then empty); TooLarge then
// tells that a side is bigger than the text limit or has too many lines.
type ConflictDiffView struct {
	Item     ConflictItem `json:"item"`
	Text     bool         `json:"text"`
	TooLarge bool         `json:"too_large,omitempty"`
	// Identical: both sides exist and were found to have the same content
	// (API level 4). False also if comparing huge files took too long.
	Identical bool       `json:"identical"`
	Lines     []DiffLine `json:"lines"`
}

// ResolveExpect is what the caller saw of both sides of a copy (from the
// listing); resolve skips the copy as "changed" if either side differs.
type ResolveExpect struct {
	Copy    ConflictSide `json:"copy"`
	Current ConflictSide `json:"current"`
}

// ResolveItem names one conflict copy to resolve.
type ResolveItem struct {
	Path   string        `json:"path"`
	Expect ResolveExpect `json:"expect"`
}

// ResolveRequest resolves conflict copies; Keep is "current" or "copy".
type ResolveRequest struct {
	Keep  string        `json:"keep"`
	Items []ResolveItem `json:"items"`
}

// ResolveItemResult is the outcome for one copy. Result is "resolved" or
// "skipped"; Reason is set when skipped ("changed", "not_found",
// "ambiguous", "not_regular" or "error: ...").
type ResolveItemResult struct {
	Path        string `json:"path"`
	CurrentPath string `json:"current_path"`
	Result      string `json:"result"`
	Reason      string `json:"reason,omitempty"`
	Origin      string `json:"origin,omitempty"`
}

// ResolveResult lists every requested copy in request order.
type ResolveResult struct {
	Items    []ResolveItemResult `json:"items"`
	Resolved int                 `json:"resolved"`
	Skipped  int                 `json:"skipped"`
}

type NotifyTestRequest struct {
	Channel string `json:"channel"`
}

type RemoteSetRequest struct {
	Target string `json:"target"`
}
