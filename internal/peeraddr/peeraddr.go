// Package peeraddr validates the fixed Syncthing addresses a device
// announces for itself in pool ledgers (see Phase-2 spec §3.2).
package peeraddr

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	MaxAddresses = 8
	MaxLen       = 255
)

var schemes = []string{"tcp", "tcp4", "tcp6", "quic", "quic4", "quic6"}

// Validate checks one address and returns its canonical form
// "scheme://host:port" with a lower-case scheme and host and a port
// without leading zeros.
func Validate(addr string) (string, error) {
	bad := func(why string) (string, error) { return "", fmt.Errorf("invalid address %q: %s", addr, why) }
	if strings.ContainsFunc(addr, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return bad("contains control characters")
	}
	// Hosts are ASCII only: no IDN, no bidi/format characters that could
	// make an address look like another one in output.
	if strings.ContainsFunc(addr, func(r rune) bool { return r > '~' }) {
		return bad("contains non-ASCII characters")
	}
	a := strings.Trim(addr, " ")
	if a == "" || len(a) > MaxLen {
		return bad(fmt.Sprintf("must be 1-%d bytes", MaxLen))
	}
	if strings.Contains(a, " ") {
		return bad("contains spaces")
	}
	u, err := url.Parse(a)
	if err != nil {
		return bad(err.Error())
	}
	if !slices.Contains(schemes, u.Scheme) {
		return bad("scheme must be one of " + strings.Join(schemes, ", "))
	}
	if u.Opaque != "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return bad("only scheme://host:port is allowed")
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host == "" {
		return bad("needs host:port")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return bad("port must be 1-65535")
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(host), strconv.Itoa(n)), nil
}

// Normalize validates user input: every address must be valid and there
// may be at most MaxAddresses distinct ones. The result is sorted, without
// duplicates, and never nil.
func Normalize(addrs []string) ([]string, error) {
	out := []string{}
	for _, a := range addrs {
		c, err := Validate(a)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > MaxAddresses {
		return nil, fmt.Errorf("at most %d addresses allowed, got %d", MaxAddresses, len(out))
	}
	return out, nil
}

// Filter keeps the valid addresses of data read from other devices
// (canonical, sorted, deduplicated, at most MaxAddresses) and returns the
// rest as dropped.
func Filter(addrs []string) (valid, dropped []string) {
	for _, a := range addrs {
		if c, err := Validate(a); err == nil {
			valid = append(valid, c)
		} else {
			dropped = append(dropped, a)
		}
	}
	slices.Sort(valid)
	valid = slices.Compact(valid)
	if len(valid) > MaxAddresses {
		dropped = append(dropped, valid[MaxAddresses:]...)
		valid = valid[:MaxAddresses]
	}
	return valid, capDropped(dropped)
}

// capDropped bounds what is kept (and logged) of another device's invalid
// input: at most MaxAddresses entries of at most MaxLen bytes each; the
// last entry summarizes the rest.
func capDropped(dropped []string) []string {
	if len(dropped) > MaxAddresses {
		rest := len(dropped) - (MaxAddresses - 1)
		dropped = append(dropped[:MaxAddresses-1:MaxAddresses-1], fmt.Sprintf("…and %d more", rest))
	}
	for i, d := range dropped {
		if len(d) > MaxLen {
			dropped[i] = strings.ToValidUTF8(d[:MaxLen], "")
		}
	}
	return dropped
}
