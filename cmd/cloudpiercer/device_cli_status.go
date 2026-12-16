package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

type deviceConnectionObservation struct {
	Connected bool      `json:"connected"`
	Observed  time.Time `json:"observed"`
}

func connectionObserver(pair string) func(bool) {
	path := filepath.Join(pair, "connection.json")
	return func(connected bool) {
		if err := saveConnectionObservation(path, deviceConnectionObservation{Connected: connected, Observed: time.Now()}); err != nil {
			log.Printf("connection status unavailable: %v", err)
		}
	}
}

func saveConnectionObservation(path string, observation deviceConnectionObservation) error {
	data, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".connection-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// This is an observation of the verified Device control connection, not
// proof of consumer authorization or a tool invocation. Never interpret a
// scheduler's running state, a stale observation or a dead process as online.
func connectionSummary(pair string) string {
	f, err := lockPairedDevice(pair)
	if err == nil {
		f.Close()
		return "Connection: not running locally"
	}
	if !errors.Is(err, errDeviceLockBusy) {
		return "Connection: unknown (local device state unavailable)"
	}
	path := filepath.Join(pair, "connection.json")
	if err := checkPrivatePath(path); err != nil {
		return "Connection: unknown (no current transport observation)"
	}
	data, err := os.ReadFile(path)
	var v deviceConnectionObservation
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &v) != nil {
		return "Connection: unknown (invalid transport observation)"
	}
	return describeConnection(v, time.Now())
}

func describeConnection(v deviceConnectionObservation, now time.Time) string {
	age := now.Sub(v.Observed)
	// The reverse control heartbeat times out after 45 seconds. A delayed or
	// crashed observer cannot claim indefinite connectivity.
	if v.Observed.IsZero() || age < 0 || age > 60*time.Second {
		return "Connection: unknown (transport observation expired)"
	}
	if !v.Connected {
		return "Connection: disconnected (last observed " + v.Observed.Format(time.RFC3339) + ")"
	}
	return fmt.Sprintf("Connection: connected (control channel confirmed %s)", v.Observed.Format(time.RFC3339))
}
