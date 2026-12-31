package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestAllTopicsOrder(t *testing.T) {
	want := []string{"status", "pools", "conflicts", "alarms", "backup"}
	if !slices.Equal(AllTopics, want) {
		t.Fatalf("AllTopics = %v, want %v", AllTopics, want)
	}
	if APILevel != 7 {
		t.Fatalf("APILevel = %d, want 7", APILevel)
	}
}

func TestWatchEventJSON(t *testing.T) {
	ev := WatchEvent{Boot: "0123456789abcdef", Rev: 42, Topics: []string{TopicPools},
		Summary: WatchSummary{Overall: OverallProblem, Pools: 2, SyncingPools: 1, Conflicts: 3, ConflictFiles: 2, AlarmsUnacked: 1,
			Problems: []WatchProblem{{Kind: ProblemConflict, PoolID: "abc", Pool: "Über", Count: 3, Files: 2}, {Kind: ProblemAlarm, Count: 1}}}}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"boot":"0123456789abcdef","rev":42,"topics":["pools"],"summary":{"paused":false,"overall":"problem","pools":2,"syncing_pools":1,"conflicts":3,"conflict_files":2,"alarms_unacked":1,` +
		`"problems":[{"kind":"conflict","pool_id":"abc","pool":"Über","count":3,"files":2},{"kind":"alarm","count":1}]}}`
	if string(b) != want {
		t.Fatalf("json\n got %s\nwant %s", b, want)
	}
}

func TestStatusViewHasAPILevel(t *testing.T) {
	b, _ := json.Marshal(StatusView{APILevel: APILevel})
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["api_level"] != float64(7) {
		t.Fatalf("api_level = %v in %s", m["api_level"], b)
	}
}

func TestErrorWithCode(t *testing.T) {
	err := ErrorWithCode(KindUsage, CodeRemoteSettingsDenied, "only on the hub (%s)", "projects")
	if KindOf(err) != KindUsage || CodeOf(err) != CodeRemoteSettingsDenied || err.Error() != "only on the hub (projects)" {
		t.Fatalf("got kind=%s code=%q msg=%q", KindOf(err), CodeOf(err), err)
	}
	// a code survives wrapping, also by WithKind (outer *Error without code)
	wrapped := WithKind(KindConflict, fmt.Errorf("hub: %w", err))
	if CodeOf(wrapped) != CodeRemoteSettingsDenied {
		t.Fatalf("code lost through wrapping: %q", CodeOf(wrapped))
	}
	if CodeOf(Errorf(KindUsage, "plain")) != "" || CodeOf(errors.New("x")) != "" || CodeOf(nil) != "" {
		t.Fatal("code without ErrorWithCode")
	}
	b, _ := json.Marshal(err)
	if string(b) != `{"kind":"usage","error":"only on the hub (projects)","code":"remote_settings_denied"}` {
		t.Fatalf("json %s", b)
	}
	b, _ = json.Marshal(Errorf(KindUsage, "plain"))
	if string(b) != `{"kind":"usage","error":"plain"}` {
		t.Fatalf("code must be omitted when empty: %s", b)
	}
}

func TestRequestDTOsKeepJSONNames(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{CreatePoolRequest{Name: "a", Path: "/p"}, `{"name":"a","path":"/p"}`}, // without "software": daemons before API level 7 refuse it
		{CreatePoolRequest{Name: "a", Path: "/p", Software: true}, `{"name":"a","path":"/p","software":true}`},
		{JoinRequest{Code: "BLK1-X", Path: "/p", Name: "n"}, `{"code":"BLK1-X","path":"/p","name":"n"}`},
		{RemoveMemberRequest{Device: "D"}, `{"device":"D"}`},
		{DeviceNameRequest{Name: "lap"}, `{"name":"lap"}`},
		{DeviceAddressesRequest{Addresses: []string{"tcp://h:1"}}, `{"addresses":["tcp://h:1"]}`},
		{IgnorePatterns{Patterns: []string{"*.tmp"}}, `{"patterns":["*.tmp"]}`},
		{InviteView{Code: "BLK1-X"}, `{"code":"BLK1-X"}`},
		{ConflictsView{Files: []string{"a"}, Items: []ConflictItem{}}, `{"files":["a"],"items":[],"file_count":0,"keep_versions_s":0}`},
		{NotifyTestRequest{Channel: "ntfy"}, `{"channel":"ntfy"}`},
		{RemoteSetRequest{Target: "docker"}, `{"target":"docker"}`},
	} {
		b, err := json.Marshal(c.v)
		if err != nil || string(b) != c.want {
			t.Errorf("%T: %s %v, want %s", c.v, b, err, c.want)
		}
	}
}

func TestPoolDetailJSONIsFlat(t *testing.T) {
	b, _ := json.Marshal(PoolDetail{PoolSummary: PoolSummary{ID: "x", Name: "n"}})
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "n" || m["id"] != "x" || m["PoolSummary"] != nil {
		t.Fatalf("PoolDetail must be flat: %s", b)
	}
}
