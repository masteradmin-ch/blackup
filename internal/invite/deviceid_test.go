package invite

import (
	"encoding/hex"
	"testing"
)

var deviceVectors = []struct{ id, hex string }{
	{"BQTEDF5-Q6UTW6T-WTW3ITZ-GHSDAMH-TLXNO2W-YYZG7S2-7DAWJML-AYC27Q5", "0c264197b0f5276f5a76da27931e430326bbb5dab631937e5f182c962c1816bf"},
	{"VWUKRIA-POPOL6J-Y7PUIWA-TYSX4RX-IB57UEA-RRTRLQM-U7FLZ7N-5ULEAQU", "ada8a8a00f73dcbf63efa22c09e257e4501efe84046338ae14f9579fb7b45901"},
}

func TestDeviceIDRoundTrip(t *testing.T) {
	for _, v := range deviceVectors {
		b, err := DeviceIDToBytes(v.id)
		if err != nil {
			t.Fatalf("DeviceIDToBytes(%s): %v", v.id, err)
		}
		if got := hex.EncodeToString(b[:]); got != v.hex {
			t.Fatalf("bytes = %s, want %s", got, v.hex)
		}
		if got := DeviceIDFromBytes(b); got != v.id {
			t.Fatalf("DeviceIDFromBytes = %s, want %s", got, v.id)
		}
	}
}

func TestDeviceIDAcceptsLowercaseAndNoDashes(t *testing.T) {
	if _, err := DeviceIDToBytes("bqtedf5q6utw6twtw3itzghsdamhtlxno2wyyzg7s27dawjmlayc27q5"); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceIDRejectsBadCheckDigit(t *testing.T) {
	bad := "BQTEDF5-Q6UTW6T-WTW3ITZ-GHSDAMH-TLXNO2W-YYZG7S2-7DAWJML-AYC27Q6"
	if _, err := DeviceIDToBytes(bad); err == nil {
		t.Fatal("expected error for wrong check digit")
	}
	if ValidDeviceID(bad) || !ValidDeviceID(deviceVectors[0].id) {
		t.Fatal("ValidDeviceID wrong")
	}
}
