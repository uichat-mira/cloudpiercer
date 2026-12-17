package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// One durable snapshot owns active and retired credentials and managed owners.
// Consumer and tool grants remain in the independent registry configuration.
type liveBindings struct {
	path     string
	registry *gateway.Registry
	applied  [32]byte
	mu       sync.Mutex
	snapshot pinSnapshot
}

func newLiveBindings(path string, r *gateway.Registry) (*liveBindings, error) {
	b := &liveBindings{path: path, registry: r}
	if err := b.reload(func(transport.Principal) {}); err != nil {
		return nil, err
	}
	r.DeviceDetails = b.deviceDetails
	return b, nil
}
func (b *liveBindings) reload(disconnect func(transport.Principal)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, err := mid.ReadConfigFile(b.path)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if digest == b.applied {
		return nil
	}
	var snapshot pinSnapshot
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&snapshot); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("invalid trailing pin snapshot")
	}
	bindings, history, err := snapshot.bindings()
	if err != nil {
		return err
	}

	retired, err := b.registry.ReplacePinSnapshot(bindings, history)
	if err != nil {
		return err
	}
	for _, p := range retired {
		disconnect(p)
	}
	b.loadProfiles(snapshot.Devices)
	b.snapshot = snapshot
	b.applied = digest
	return nil
}
func (b *liveBindings) watch(ctx context.Context, disconnect func(transport.Principal)) {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := b.reload(disconnect); err != nil {
				if !failed {
					log.Printf("device bindings reload rejected; previous snapshot retained: %v", err)
				}
				failed = true
			} else if failed {
				log.Print("device bindings snapshot valid again")
				failed = false
			}
		}
	}
}

// A managed server is the only writer; operator-managed mode retains its
// existing read-only watcher. Ownership and retirement share the pin snapshot.
type pinEntry struct {
	deviceProfile `json:"-"`
	ID            string  `json:"id"`
	Pin           *string `json:"pin"`
	Owner         string  `json:"owner,omitempty"`
}
type retiredEntry struct {
	ID  string `json:"id"`
	Pin string `json:"pin"`
}
type pinSnapshot struct {
	Devices []pinEntry      `json:"devices"`
	Retired *[]retiredEntry `json:"retired"`
}

func (s pinSnapshot) bindings() ([]gateway.DeviceBinding, []gateway.DeviceBinding, error) {
	active := make([]gateway.DeviceBinding, 0, len(s.Devices))
	for _, v := range s.Devices {
		if v.Pin == nil {
			return nil, nil, errors.New("explicit pin or empty pin required")
		}
		p, err := parseOptionalPin(*v.Pin)
		if err != nil {
			return nil, nil, err
		}
		active = append(active, gateway.DeviceBinding{ID: v.ID, Principal: p, Owner: v.Owner})
	}
	if s.Retired == nil {
		return nil, nil, errors.New("explicit retired credential ledger required")
	}
	history := make([]gateway.DeviceBinding, 0, len(*s.Retired))
	for _, v := range *s.Retired {
		p, err := parsePin(v.Pin)
		if err != nil {
			return nil, nil, err
		}
		history = append(history, gateway.DeviceBinding{ID: v.ID, Principal: p})
	}
	return active, history, nil
}
func (b *liveBindings) slot(id string) (pinEntry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range b.snapshot.Devices {
		if v.ID == id {
			return v, true
		}
	}
	return pinEntry{}, false
}
func (b *liveBindings) ownedSlots(owner string) []pinEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	var slots []pinEntry
	for _, v := range b.snapshot.Devices {
		if owner != "" && v.Owner == owner {
			slots = append(slots, v)
		}
	}
	return slots
}

func (b *liveBindings) change(id, owner, expected, replacement string, disconnect func(transport.Principal)) error {
	return b.changeWithProfile(id, owner, expected, replacement, disconnect, deviceProfile{})
}
func (b *liveBindings) changeWithProfile(id, owner, expected, replacement string, disconnect func(transport.Principal), profile deviceProfile) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := pinSnapshot{Devices: append([]pinEntry(nil), b.snapshot.Devices...)}
	history := append([]retiredEntry{}, (*b.snapshot.Retired)...)
	next.Retired = &history
	index := -1
	for i, v := range next.Devices {
		if v.ID != id {
			continue
		}
		if v.Pin == nil || *v.Pin != expected || (v.Owner != "" && v.Owner != owner) || (expected != "" && v.Owner != owner) || owner == "" || expected == replacement {
			return errors.New("device state changed or not owned")
		}
		if expected != "" {
			history = append(history, retiredEntry{ID: id, Pin: expected})
		}
		next.Devices[i].deviceProfile = deviceProfile{}
		next.Devices[i].Pin = &replacement
		next.Devices[i].Owner = owner
		index = i
		break
	}
	if index < 0 {
		if !b.registry.AccountOwned() || owner == "" || expected != "" || replacement == "" {
			return errors.New("unknown device slot")
		}
		index = len(next.Devices)
		next.Devices = append(next.Devices, pinEntry{ID: id, Pin: &replacement, Owner: owner})
	}
	active, retired, err := next.bindings()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	removed, err := b.registry.CommitPinSnapshot(active, retired, func() error {
		// Publish the new profile before its credential becomes visible.
		if err := b.saveProfile(&next.Devices[index], profile); err != nil {
			return err
		}
		err := replaceBindingFile(b.path, b.applied, data)
		if err != nil && profile != (deviceProfile{}) {
			_ = os.Remove(b.profilePath(replacement))
		}
		return err
	})
	if err != nil {
		return err
	}
	if expected != "" {
		if err := os.Remove(b.profilePath(expected)); err != nil && !os.IsNotExist(err) {
			log.Print("retired device profile removal failed")
		}
	}
	b.snapshot = next
	b.applied = sha256.Sum256(data)
	for _, p := range removed {
		disconnect(p)
	}
	return nil
}
func replaceBindingFile(path string, expected [32]byte, data []byte) error {
	if len(data) > 1<<20 {
		return errors.New("binding ledger exceeds limit")
	}
	// Detect accidental external edits; the directory must be owned by the
	// server operator and not shared with another writer.
	old, err := mid.ReadConfigFile(path)
	if err != nil {
		return err
	}
	if sha256.Sum256(old) != expected {
		return errors.New("binding snapshot changed outside managed server")
	}
	return publishFile(path, data)
}
func publishFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".bindings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	// Rename is the publication point. Do not report a failed transaction
	// after publishing a new authoritative file.
	d, err := os.Open(dir)
	if err == nil {
		err = d.Sync()
		_ = d.Close()
	}
	if err != nil {
		log.Print("binding snapshot directory sync failed; check storage durability")
	}
	return nil
}
