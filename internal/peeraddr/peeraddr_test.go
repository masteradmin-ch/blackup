package peeraddr

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidateAccepts(t *testing.T) {
	for in, want := range map[string]string{
		"tcp://203.0.113.5:22000":      "tcp://203.0.113.5:22000",
		"quic://hub.example.org:22000": "quic://hub.example.org:22000",
		"tcp4://1.2.3.4:1":             "tcp4://1.2.3.4:1",
		"tcp6://[2001:db8::1]:65535":   "tcp6://[2001:db8::1]:65535",
		"quic4://h:22001":              "quic4://h:22001",
		"quic6://[::1]:22000":          "quic6://[::1]:22000",
	} {
		got, err := Validate(in)
		if err != nil || got != want {
			t.Errorf("Validate(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestNormalizeTrimsAndLowercasesScheme(t *testing.T) {
	got, err := Normalize([]string{" TCP://[2001:db8::1]:22000 ", "Quic://h:1"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"quic://h:1", "tcp://[2001:db8::1]:22000"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestValidateRejects(t *testing.T) {
	for _, in := range []string{
		"", "dynamic", "tcp://", "tcp://host", "tcp://:22000", "tcp://h:0", "tcp://h:65536", "tcp://h:x",
		"http://h:1", "relay://h:1", "tcp://u@h:1", "tcp://h:1/path", "tcp://h:1?q=1", "tcp://h:1#f",
		"h:22000", "tcp:h:1", "tcp://h h:1", "tcp://h:1\n", "tcp://" + strings.Repeat("a", 250) + ":22000",
	} {
		if _, err := Validate(in); err == nil {
			t.Errorf("Validate(%q) accepted", in)
		}
	}
}

func TestNormalizeDedupSortAndLimit(t *testing.T) {
	got, err := Normalize([]string{"tcp://b:1", "tcp://a:1", "tcp://b:1"})
	if err != nil || !slices.Equal(got, []string{"tcp://a:1", "tcp://b:1"}) {
		t.Fatalf("got %v %v", got, err)
	}
	var many []string
	for i := range MaxAddresses + 1 {
		many = append(many, "tcp://h:"+string(rune('1'+i)))
	}
	if _, err := Normalize(many); err == nil {
		t.Fatal("more than MaxAddresses accepted")
	}
	if _, err := Normalize([]string{"tcp://a:1", "bogus"}); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("err = %v, want it to name the bad address", err)
	}
	empty, err := Normalize(nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("Normalize(nil) = %#v, %v", empty, err)
	}
}

func TestFilterDropsInvalidAndCaps(t *testing.T) {
	in := []string{"tcp://z:1", "bogus", "TCP://a:1", "tcp://a:1"}
	for i := range MaxAddresses {
		in = append(in, "quic://q"+string(rune('a'+i))+":1")
	}
	valid, dropped := Filter(in)
	if len(valid) != MaxAddresses || valid[0] != "quic://qa:1" {
		t.Fatalf("valid = %v", valid)
	}
	if !slices.Contains(dropped, "bogus") || !slices.Contains(dropped, "tcp://z:1") {
		t.Fatalf("dropped = %v", dropped)
	}
}

func TestValidateRejectsNonASCIIAndFormatCharsInHost(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"tcp://\u202egood:1", false},
		{"tcp://hé:1", false},
		{"tcp://h\u200bx:1", false},
		{"quic://\u00a0h:1", false},
		{"tcp://[2001:db8::1]:22000", true},
		{"tcp://hub-1.example.org:22000", true},
		{"tcp://10.0.0.1:1", true},
	} {
		_, err := Validate(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("Validate(%q) err=%v, want ok=%v", tc.in, err, tc.ok)
		}
	}
}

func TestFilterCapsDroppedList(t *testing.T) {
	var in []string
	for i := range 20 {
		in = append(in, fmt.Sprintf("bad%d-", i)+strings.Repeat("x", 1000))
	}
	valid, dropped := Filter(in)
	if len(valid) != 0 || len(dropped) != MaxAddresses {
		t.Fatalf("valid %d dropped %d", len(valid), len(dropped))
	}
	for _, d := range dropped[:MaxAddresses-1] {
		if len(d) > MaxLen || !strings.HasPrefix(d, "bad") {
			t.Fatalf("entry not truncated: %d bytes", len(d))
		}
	}
	if dropped[MaxAddresses-1] != "…and 13 more" {
		t.Fatalf("last = %q", dropped[MaxAddresses-1])
	}
	// Truncation never splits a rune.
	_, dropped = Filter([]string{strings.Repeat("é", 200)})
	if len(dropped) != 1 || len(dropped[0]) > MaxLen || !utf8.ValidString(dropped[0]) {
		t.Fatalf("%q", dropped)
	}
	// Exactly MaxAddresses dropped entries are kept as they are.
	_, dropped = Filter(in[:MaxAddresses])
	if len(dropped) != MaxAddresses || !strings.HasPrefix(dropped[MaxAddresses-1], "bad7-") {
		t.Fatalf("%q", dropped)
	}
}

func TestValidateCanonicalizesPortAndHostCase(t *testing.T) {
	for in, want := range map[string]string{
		"tcp://H:007":                "tcp://h:7",
		"tcp://Example.COM:22000":    "tcp://example.com:22000",
		"TCP://[2001:DB8::1]:022000": "tcp://[2001:db8::1]:22000",
		"quic://host:00001":          "quic://host:1",
		"tcp://192.0.2.1:22000":      "tcp://192.0.2.1:22000",
	} {
		got, err := Validate(in)
		if err != nil || got != want {
			t.Errorf("Validate(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	valid, _ := Filter([]string{"tcp://H:007", "tcp://h:7"})
	if !slices.Equal(valid, []string{"tcp://h:7"}) {
		t.Errorf("Filter did not deduplicate: %v", valid)
	}
}
