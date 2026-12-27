package invite

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// LabelPrefix marks the folder label a joining device uses to carry its proof.
const LabelPrefix = "blackup-join:v1:"

// RemovedLabelPrefix marks the label of the removal notice folder. The rest
// is a comma separated list of "<device>=<lamport>": for each notified
// device the lamport of the event that removed it, so a device can tell a
// notice that predates its re-join (from a member lagging behind) from a
// current one.
const RemovedLabelPrefix = "blackup-removed:v1:"

// Proof binds knowledge of the pool secret to the joining device's ID.
func Proof(secret []byte, poolID, deviceID string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("blackup-join-v1"))
	m.Write([]byte{0})
	m.Write([]byte(poolID))
	m.Write([]byte{0})
	m.Write([]byte(canonicalDeviceID(deviceID)))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// canonicalDeviceID normalizes a device ID so that dashed, undashed,
// lowercase and whitespace-padded spellings of the same ID produce the same
// proof. Strings that don't parse as a valid device ID fall back to a
// simple trim+uppercase normalization.
func canonicalDeviceID(deviceID string) string {
	if b, err := DeviceIDToBytes(deviceID); err == nil {
		return DeviceIDFromBytes(b)
	}
	return strings.ToUpper(strings.TrimSpace(deviceID))
}

// VerifyProof checks a proof in constant time.
func VerifyProof(secret []byte, poolID, deviceID, proof string) bool {
	if len(secret) == 0 || proof == "" {
		return false
	}
	return hmac.Equal([]byte(Proof(secret, poolID, deviceID)), []byte(proof))
}

// JoinLabel builds the folder label that carries the proof.
func JoinLabel(proof string) string { return LabelPrefix + proof }

// ProofFromLabel extracts the proof from a join folder label.
func ProofFromLabel(label string) (string, bool) {
	p, ok := strings.CutPrefix(label, LabelPrefix)
	return p, ok && p != ""
}

// RemovedLabel builds the removal notice label (devices sorted, so the label
// is stable).
func RemovedLabel(removals map[string]uint64) string {
	parts := make([]string, 0, len(removals))
	for _, dev := range slices.Sorted(maps.Keys(removals)) {
		parts = append(parts, dev+"="+strconv.FormatUint(removals[dev], 10))
	}
	return RemovedLabelPrefix + strings.Join(parts, ",")
}

// RemovalLamport returns the lamport of device's removal from a removal
// notice label; ok is false if the label is malformed or does not name the
// device.
func RemovalLamport(label, device string) (lamport uint64, ok bool) {
	rest, ok := strings.CutPrefix(label, RemovedLabelPrefix)
	if !ok {
		return 0, false
	}
	want := canonicalDeviceID(device)
	for part := range strings.SplitSeq(rest, ",") {
		dev, num, found := strings.Cut(part, "=")
		if !found || canonicalDeviceID(dev) != want {
			continue
		}
		n, err := strconv.ParseUint(num, 10, 64)
		if err != nil || n == 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}
