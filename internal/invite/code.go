package invite

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	Prefix       = "BLK1-"
	SecretSize   = 32
	PoolIDSize   = 10
	MaxDevices   = 16
	MaxNameBytes = 64
	formatV1     = 1
)

var (
	ErrMalformed = errors.New("invite code is malformed")
	ErrChecksum  = errors.New("invite code checksum mismatch (incomplete or mistyped?)")
	ErrVersion   = errors.New("invite code version is not supported by this blackup")
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Code is the content of an invite code.
type Code struct {
	PoolID  string   // 16 lowercase base32 chars
	Secret  []byte   // SecretSize bytes
	Name    string   // pool display name
	Devices []string // Syncthing device IDs of members at issue time
}

// randRead is crypto/rand.Read, overridable in tests to simulate RNG failure.
var randRead = rand.Read

// NewPoolID returns a fresh random pool ID.
func NewPoolID() (string, error) {
	b := make([]byte, PoolIDSize)
	if _, err := randRead(b); err != nil {
		return "", err
	}
	return strings.ToLower(b32.EncodeToString(b)), nil
}

var poolIDRE = regexp.MustCompile(`^[a-z2-7]{16}$`)

// ValidPoolID reports whether id has exactly the form NewPoolID produces
// (16 base32 characters, lower case). It is the single check used wherever
// a pool ID becomes a file name.
func ValidPoolID(id string) bool { return poolIDRE.MatchString(id) }

// NewSecret returns a fresh random pool secret.
func NewSecret() ([]byte, error) {
	b := make([]byte, SecretSize)
	if _, err := randRead(b); err != nil {
		return nil, err
	}
	return b, nil
}

// hasControlRune reports whether s contains any Unicode control character
// (e.g. ESC, newline, NUL) — pool names must be plain, printable text.
func hasControlRune(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func poolIDBytes(id string) ([]byte, error) {
	if id != strings.ToLower(id) {
		return nil, fmt.Errorf("invalid pool id %q: must be canonical lowercase", id)
	}
	b, err := b32.DecodeString(strings.ToUpper(id))
	if err != nil || len(b) != PoolIDSize {
		return nil, fmt.Errorf("invalid pool id %q", id)
	}
	return b, nil
}

// Encode serializes c as "BLK1-" + base32(version|poolID|secret|nameLen|name|n|devices|crc32).
func Encode(c Code) (string, error) {
	pid, err := poolIDBytes(c.PoolID)
	if err != nil {
		return "", err
	}
	if len(c.Secret) != SecretSize {
		return "", errors.New("invalid secret size")
	}
	if len(c.Name) > MaxNameBytes || !utf8.ValidString(c.Name) || hasControlRune(c.Name) {
		return "", errors.New("invalid pool name")
	}
	if len(c.Devices) == 0 || len(c.Devices) > MaxDevices {
		return "", fmt.Errorf("invite needs 1..%d devices", MaxDevices)
	}
	buf := []byte{formatV1}
	buf = append(buf, pid...)
	buf = append(buf, c.Secret...)
	buf = append(buf, byte(len(c.Name)))
	buf = append(buf, c.Name...)
	buf = append(buf, byte(len(c.Devices)))
	for _, d := range c.Devices {
		raw, err := DeviceIDToBytes(d)
		if err != nil {
			return "", fmt.Errorf("device %q: %w", d, err)
		}
		buf = append(buf, raw[:]...)
	}
	buf = binary.BigEndian.AppendUint32(buf, crc32.ChecksumIEEE(buf))
	return Prefix + b32.EncodeToString(buf), nil
}

// stripZeroWidth removes zero-width characters (U+200B-U+200D, U+FEFF) that
// some chat/mail clients insert invisibly when text is copied or wrapped.
func stripZeroWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 0x200B, 0x200C, 0x200D, 0xFEFF: // ZWSP, ZWNJ, ZWJ, BOM/ZWNBSP
			return -1
		}
		return r
	}, s)
}

// Decode parses an invite code. Whitespace anywhere, zero-width characters
// and lowercase letters are tolerated.
func Decode(s string) (Code, error) {
	s = strings.ToUpper(strings.Join(strings.Fields(stripZeroWidth(s)), ""))
	if !strings.HasPrefix(s, Prefix) {
		return Code{}, ErrMalformed
	}
	raw, err := b32.DecodeString(s[len(Prefix):])
	if err != nil {
		return Code{}, ErrMalformed
	}
	const minLen = 1 + PoolIDSize + SecretSize + 1 + 1 + 4
	if len(raw) == 0 {
		return Code{}, ErrMalformed
	}
	if len(raw) < minLen {
		// valid base32 but too short: most likely truncated when copied
		return Code{}, ErrChecksum
	}
	body, sum := raw[:len(raw)-4], binary.BigEndian.Uint32(raw[len(raw)-4:])
	if crc32.ChecksumIEEE(body) != sum {
		return Code{}, ErrChecksum
	}
	if body[0] != formatV1 {
		return Code{}, ErrVersion
	}
	r := reader{b: body[1:]}
	pid := r.take(PoolIDSize)
	secret := r.take(SecretSize)
	name := r.take(int(r.byte()))
	n := int(r.byte())
	if r.err || n == 0 || n > MaxDevices {
		return Code{}, ErrMalformed
	}
	c := Code{
		PoolID: strings.ToLower(b32.EncodeToString(pid)),
		Secret: append([]byte(nil), secret...),
		Name:   string(name),
	}
	for i := 0; i < n; i++ {
		var d [32]byte
		copy(d[:], r.take(32))
		c.Devices = append(c.Devices, DeviceIDFromBytes(d))
	}
	if r.err || len(r.b) != 0 || !utf8.ValidString(c.Name) || len(c.Name) > MaxNameBytes || hasControlRune(c.Name) {
		return Code{}, ErrMalformed
	}
	return c, nil
}

type reader struct {
	b   []byte
	err bool
}

func (r *reader) take(n int) []byte {
	if r.err || n > len(r.b) {
		r.err = true
		return make([]byte, n)
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) byte() byte { return r.take(1)[0] }
