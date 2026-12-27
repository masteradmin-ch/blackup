package invite

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"strings"
	"testing"
)

func sampleCode(t *testing.T) Code {
	t.Helper()
	id, err := NewPoolID()
	if err != nil {
		t.Fatal(err)
	}
	secret, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	return Code{PoolID: id, Secret: secret, Name: "Projekte Übersicht", Devices: []string{deviceVectors[0].id, deviceVectors[1].id}}
}

func TestNewPoolIDFormat(t *testing.T) {
	id, err := NewPoolID()
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 16 || strings.ToLower(id) != id {
		t.Fatalf("pool id %q: want 16 lowercase chars", id)
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	for _, r := range id {
		if !strings.ContainsRune(alphabet, r) {
			t.Fatalf("pool id %q: char %q is not lowercase base32", id, r)
		}
	}
}

func TestNewSecretFailure(t *testing.T) {
	orig := randRead
	defer func() { randRead = orig }()
	wantErr := errors.New("boom")
	randRead = func([]byte) (int, error) { return 0, wantErr }

	b, err := NewSecret()
	if !errors.Is(err, wantErr) {
		t.Fatalf("NewSecret() err = %v, want %v", err, wantErr)
	}
	if b != nil {
		t.Fatalf("NewSecret() = %v, want nil on failure", b)
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	c := sampleCode(t)
	s, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, Prefix) {
		t.Fatalf("missing prefix: %s", s)
	}
	got, err := Decode(s)
	if err != nil {
		t.Fatal(err)
	}
	if got.PoolID != c.PoolID || !bytes.Equal(got.Secret, c.Secret) || got.Name != c.Name || strings.Join(got.Devices, ",") != strings.Join(c.Devices, ",") {
		t.Fatalf("round trip mismatch: %+v vs %+v", got, c)
	}
}

func TestDecodeToleratesCopyPasteNoise(t *testing.T) {
	c := sampleCode(t)
	s, _ := Encode(c)
	noisy := "  " + strings.ToLower(s[:20]) + "\n" + s[20:40] + " \r\n\t" + s[40:] + "\n"
	if _, err := Decode(noisy); err != nil {
		t.Fatalf("noisy code rejected: %v", err)
	}

	// Zero-width characters (invisible in most clients) inserted by chat/mail
	// apps when text is copied or reflowed must also be tolerated.
	zwsp, zwnj, zwj, bom := string(rune(0x200B)), string(rune(0x200C)), string(rune(0x200D)), string(rune(0xFEFF))
	zw := bom + s[:10] + zwsp + s[10:20] + zwnj + zwj + s[20:] + zwsp
	if _, err := Decode(zw); err != nil {
		t.Fatalf("zero-width noise rejected: %v", err)
	}
}

func TestDecodeErrors(t *testing.T) {
	c := sampleCode(t)
	s, _ := Encode(c)
	flip := []byte(s)
	i := len(Prefix) + 10
	if flip[i] == 'A' {
		flip[i] = 'B'
	} else {
		flip[i] = 'A'
	}
	cases := []struct {
		in   string
		want error
	}{
		{"", ErrMalformed},
		{"hello", ErrMalformed},
		{Prefix, ErrMalformed},
		{Prefix + "!!!!", ErrMalformed},
		{s[:len(s)-8], ErrChecksum},
		{string(flip), ErrChecksum},
	}
	for _, tc := range cases {
		if _, err := Decode(tc.in); !errors.Is(err, tc.want) {
			t.Errorf("Decode(%.20q) = %v, want %v", tc.in, err, tc.want)
		}
	}
}

func TestEncodeValidates(t *testing.T) {
	c := sampleCode(t)
	bad := []func(*Code){
		func(c *Code) { c.PoolID = "x" },
		func(c *Code) { c.PoolID = strings.ToUpper(c.PoolID) }, // non-canonical: must be lowercase
		func(c *Code) { c.Secret = c.Secret[:5] },
		func(c *Code) { c.Name = strings.Repeat("a", MaxNameBytes+1) },
		func(c *Code) { c.Name = "bad\x1bname" }, // ESC control char
		func(c *Code) { c.Name = "bad\nname" },   // newline control char
		func(c *Code) { c.Devices = nil },
		func(c *Code) { c.Devices = []string{"nope"} },
		func(c *Code) {
			c.Devices = make([]string, MaxDevices+1)
			for i := range c.Devices {
				c.Devices[i] = deviceVectors[0].id
			}
		},
	}
	for i, mut := range bad {
		cc := c
		cc.Devices = append([]string(nil), c.Devices...)
		mut(&cc)
		if _, err := Encode(cc); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

// rawCodeFromBody appends a valid CRC32 to body and encodes it as a
// syntactically well-formed BLK1- code, letting tests construct payloads
// that Encode itself would never produce (wrong version, bad counts,
// trailing bytes, control characters, ...) to exercise Decode's structural
// validation independently of the checksum check.
func rawCodeFromBody(body []byte) string {
	buf := append([]byte(nil), body...)
	buf = binary.BigEndian.AppendUint32(buf, crc32.ChecksumIEEE(buf))
	return Prefix + b32.EncodeToString(buf)
}

func TestDecodeStructuralErrors(t *testing.T) {
	poolID := make([]byte, PoolIDSize)
	secret := make([]byte, SecretSize)
	dev, err := DeviceIDToBytes(deviceVectors[0].id)
	if err != nil {
		t.Fatal(err)
	}

	// A minimal well-formed body: version, poolID, secret, name "x", 1 device.
	base := func() []byte {
		b := []byte{formatV1}
		b = append(b, poolID...)
		b = append(b, secret...)
		b = append(b, byte(1), 'x')
		b = append(b, byte(1))
		b = append(b, dev[:]...)
		return b
	}

	cases := []struct {
		name string
		body []byte
		want error
	}{
		{
			name: "unsupported version",
			body: func() []byte { b := base(); b[0] = 2; return b }(),
			want: ErrVersion,
		},
		{
			name: "zero devices",
			body: func() []byte {
				b := []byte{formatV1}
				b = append(b, poolID...)
				b = append(b, secret...)
				b = append(b, byte(1), 'x')
				b = append(b, byte(0))
				return b
			}(),
			want: ErrMalformed,
		},
		{
			name: "too many devices",
			body: func() []byte {
				b := []byte{formatV1}
				b = append(b, poolID...)
				b = append(b, secret...)
				b = append(b, byte(1), 'x')
				b = append(b, byte(MaxDevices+1))
				for i := 0; i < MaxDevices+1; i++ {
					b = append(b, dev[:]...)
				}
				return b
			}(),
			want: ErrMalformed,
		},
		{
			name: "trailing byte",
			body: func() []byte { b := base(); return append(b, 0xAB) }(),
			want: ErrMalformed,
		},
		{
			name: "name length 65 exceeds MaxNameBytes",
			body: func() []byte {
				b := []byte{formatV1}
				b = append(b, poolID...)
				b = append(b, secret...)
				name := strings.Repeat("a", 65)
				b = append(b, byte(65))
				b = append(b, name...)
				b = append(b, byte(1))
				b = append(b, dev[:]...)
				return b
			}(),
			want: ErrMalformed,
		},
		{
			name: "invalid UTF-8 name",
			body: func() []byte {
				b := []byte{formatV1}
				b = append(b, poolID...)
				b = append(b, secret...)
				b = append(b, byte(1), 0xFF)
				b = append(b, byte(1))
				b = append(b, dev[:]...)
				return b
			}(),
			want: ErrMalformed,
		},
		{
			name: "control character name",
			body: func() []byte {
				b := []byte{formatV1}
				b = append(b, poolID...)
				b = append(b, secret...)
				b = append(b, byte(1), 0x1b) // ESC, valid UTF-8 but a control rune
				b = append(b, byte(1))
				b = append(b, dev[:]...)
				return b
			}(),
			want: ErrMalformed,
		},
		{
			name: "truncated device",
			body: func() []byte {
				b := []byte{formatV1}
				b = append(b, poolID...)
				b = append(b, secret...)
				b = append(b, byte(1), 'x')
				b = append(b, byte(1))
				b = append(b, dev[:31]...) // one byte short
				return b
			}(),
			want: ErrMalformed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode(rawCodeFromBody(tc.body)); !errors.Is(err, tc.want) {
				t.Fatalf("Decode() = %v, want %v", err, tc.want)
			}
		})
	}
}

func FuzzDecode(f *testing.F) {
	s, _ := Encode(Code{PoolID: "aaaaaaaaaaaaaaaa", Secret: make([]byte, 32), Name: "x", Devices: []string{deviceVectors[0].id}})
	f.Add(s)
	f.Add("BLK1-")
	f.Add("")

	// CRC-valid but structurally malformed payloads, so the fuzzer starts
	// from inputs that pass the checksum gate and exercises the structural
	// validation (version/count/length/UTF-8/control-char checks) beyond it.
	poolID := make([]byte, PoolIDSize)
	secret := make([]byte, SecretSize)
	dev, _ := DeviceIDToBytes(deviceVectors[0].id)
	seedBody := func(extra func([]byte) []byte) []byte {
		b := []byte{formatV1}
		b = append(b, poolID...)
		b = append(b, secret...)
		b = append(b, byte(1), 'x')
		b = append(b, byte(1))
		b = append(b, dev[:]...)
		if extra != nil {
			b = extra(b)
		}
		return b
	}
	f.Add(rawCodeFromBody(func() []byte { b := seedBody(nil); b[0] = 2; return b }())) // bad version
	f.Add(rawCodeFromBody(seedBody(func(b []byte) []byte { return append(b, 0xAB) }))) // trailing byte
	f.Add(rawCodeFromBody([]byte{formatV1}))                                           // truncated right after version

	f.Fuzz(func(t *testing.T, in string) {
		c, err := Decode(in)
		if err != nil {
			return
		}
		again, err := Encode(c)
		if err != nil {
			t.Fatalf("decoded code does not re-encode: %v", err)
		}
		if _, err := Decode(again); err != nil {
			t.Fatalf("re-encoded code does not decode: %v", err)
		}
	})
}

func TestValidPoolID(t *testing.T) {
	id, err := NewPoolID()
	if err != nil || !ValidPoolID(id) {
		t.Fatalf("NewPoolID %q not valid: %v", id, err)
	}
	for _, bad := range []string{"", "../evil", "abcdabcdabcdabc", "abcdabcdabcdabcda", "ABCDABCDABCDABCD", "abcdabcdabcdabc1", "abcdabcd/bcdabcd", "abcdabcdabcdabc\n"} {
		if ValidPoolID(bad) {
			t.Errorf("ValidPoolID(%q) = true", bad)
		}
	}
}
