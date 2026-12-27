// Package invite encodes pool invite codes and the join proof derived from them.
package invite

import (
	"encoding/base32"
	"errors"
	"strings"
)

// ErrBadDeviceID is returned for strings that are not Syncthing device IDs.
var ErrBadDeviceID = errors.New("invalid device ID")

const luhnAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// DeviceIDToBytes parses a Syncthing device ID (8 groups of 7 chars, with
// Luhn-base32 check characters) into its 32 raw bytes.
func DeviceIDToBytes(id string) ([32]byte, error) {
	var out [32]byte
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(id), "-", ""))
	if len(s) != 56 {
		return out, ErrBadDeviceID
	}
	var data strings.Builder
	for i := 0; i < 56; i += 14 {
		chunk := s[i : i+14]
		c, err := luhn32(chunk[:13])
		if err != nil || c != chunk[13] {
			return out, ErrBadDeviceID
		}
		data.WriteString(chunk[:13])
	}
	raw, err := base32.StdEncoding.DecodeString(data.String() + "====")
	if err != nil || len(raw) != 32 {
		return out, ErrBadDeviceID
	}
	copy(out[:], raw)
	return out, nil
}

// DeviceIDFromBytes formats 32 raw bytes as a canonical Syncthing device ID.
func DeviceIDFromBytes(b [32]byte) string {
	s := strings.TrimRight(base32.StdEncoding.EncodeToString(b[:]), "=")
	var full strings.Builder
	for i := 0; i < 52; i += 13 {
		chunk := s[i : i+13]
		c, _ := luhn32(chunk) // cannot fail: chunk is valid base32
		full.WriteString(chunk)
		full.WriteByte(c)
	}
	f := full.String()
	parts := make([]string, 0, 8)
	for i := 0; i < 56; i += 7 {
		parts = append(parts, f[i:i+7])
	}
	return strings.Join(parts, "-")
}

// ValidDeviceID reports whether id parses as a device ID.
func ValidDeviceID(id string) bool {
	_, err := DeviceIDToBytes(id)
	return err == nil
}

func luhn32(s string) (byte, error) {
	factor, sum := 1, 0
	for i := 0; i < len(s); i++ {
		cp := strings.IndexByte(luhnAlphabet, s[i])
		if cp < 0 {
			return 0, ErrBadDeviceID
		}
		addend := factor * cp
		if factor == 2 {
			factor = 1
		} else {
			factor = 2
		}
		sum += addend/32 + addend%32
	}
	return luhnAlphabet[(32-sum%32)%32], nil
}
