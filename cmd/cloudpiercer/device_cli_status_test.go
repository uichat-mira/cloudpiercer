package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNativeCLIConnectionSummary(t *testing.T) {
	pair := filepath.Join(t.TempDir(), "pair")
	if err := createPrivateDir(pair); err != nil {
		t.Fatal(err)
	}
	lock, err := lockPairedDevice(pair)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	path := filepath.Join(pair, "connection.json")
	if got := connectionSummary(pair); !strings.Contains(got, "unknown") {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		connected bool
		age       time.Duration
		want      string
	}{
		{true, time.Second, "Connection: connected"},
		{false, time.Second, "Connection: disconnected"},
		{true, 2 * time.Minute, "Connection: unknown"},
	} {
		if err := saveConnectionObservation(path, deviceConnectionObservation{Connected: tc.connected, Observed: time.Now().Add(-tc.age)}); err != nil {
			t.Fatal(err)
		}
		if got := connectionSummary(pair); !strings.HasPrefix(got, tc.want) {
			t.Fatal(got)
		}
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if got := connectionSummary(pair); !strings.Contains(got, "not running locally") {
		t.Fatal(got)
	}
}
