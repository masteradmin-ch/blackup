package invite

import (
	"strings"
	"testing"
)

func TestProofVerify(t *testing.T) {
	secret := make([]byte, 32)
	secret[0] = 7
	dev := deviceVectors[0].id
	p := Proof(secret, "aaaaaaaaaaaaaaaa", dev)
	if !VerifyProof(secret, "aaaaaaaaaaaaaaaa", dev, p) {
		t.Fatal("valid proof rejected")
	}
	other := make([]byte, 32)
	for _, bad := range []struct {
		secret []byte
		pool   string
		dev    string
		proof  string
	}{
		{other, "aaaaaaaaaaaaaaaa", dev, p},
		{secret, "bbbbbbbbbbbbbbbb", dev, p},
		{secret, "aaaaaaaaaaaaaaaa", deviceVectors[1].id, p},
		{secret, "aaaaaaaaaaaaaaaa", dev, p + "x"},
		{secret, "aaaaaaaaaaaaaaaa", dev, ""},
		{nil, "aaaaaaaaaaaaaaaa", dev, p},
		{[]byte{}, "aaaaaaaaaaaaaaaa", dev, Proof(nil, "aaaaaaaaaaaaaaaa", dev)},
	} {
		if VerifyProof(bad.secret, bad.pool, bad.dev, bad.proof) {
			t.Errorf("invalid proof accepted: %+v", bad)
		}
	}
}

func TestProofIgnoresDeviceIDCase(t *testing.T) {
	secret := make([]byte, 32)
	dev := deviceVectors[0].id
	if Proof(secret, "p", dev) != Proof(secret, "p", " "+toLower(dev)+" ") {
		t.Fatal("device ID case/space must not matter")
	}
	dashless := strings.ReplaceAll(dev, "-", "")
	if Proof(secret, "p", dev) != Proof(secret, "p", dashless) {
		t.Fatal("device ID dash formatting must not matter")
	}
	if Proof(secret, "p", dev) != Proof(secret, "p", " "+toLower(dashless)+" ") {
		t.Fatal("device ID dashless lowercase spelling must not matter")
	}
}

func toLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func TestLabel(t *testing.T) {
	l := JoinLabel("abc")
	if l != "blackup-join:v1:abc" {
		t.Fatalf("label = %q", l)
	}
	if p, ok := ProofFromLabel(l); !ok || p != "abc" {
		t.Fatalf("ProofFromLabel = %q,%v", p, ok)
	}
	for _, bad := range []string{"", "blackup-join:v1:", "other", "blackup-join:v2:abc"} {
		if _, ok := ProofFromLabel(bad); ok {
			t.Errorf("ProofFromLabel(%q) ok", bad)
		}
	}
}

func TestRemovedLabel(t *testing.T) {
	a, b := "AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA", "BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB-BBBBBBB"
	l := RemovedLabel(map[string]uint64{b: 9, a: 4})
	if l != RemovedLabelPrefix+a+"="+"4,"+b+"=9" {
		t.Fatalf("label = %q (must be sorted, stable)", l)
	}
	if got, ok := RemovalLamport(l, b); !ok || got != 9 {
		t.Fatalf("lamport for b = %d, %v", got, ok)
	}
	if got, ok := RemovalLamport(l, strings.ToLower(a)); !ok || got != 4 {
		t.Fatalf("lamport for a (lower case) = %d, %v", got, ok)
	}
	for _, bad := range []string{"", "blackup-removed:v1", RemovedLabelPrefix, RemovedLabelPrefix + a + "=x", RemovedLabelPrefix + a + "=0", RemovedLabelPrefix + a, "other:" + a + "=3"} {
		if _, ok := RemovalLamport(bad, a); ok {
			t.Errorf("RemovalLamport(%q) ok", bad)
		}
	}
	if _, ok := RemovalLamport(l, "CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC-CCCCCCC"); ok {
		t.Fatal("device not in label found")
	}
}
