package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// Keep optional display data out of the strict, rollback-sensitive pin ledger.
type deviceProfile struct {
	Info deviceinfo.Info `json:"info"`
	Name string          `json:"name,omitempty"`
}

func (s pinEntry) displayName() string {
	if s.Name != "" {
		return s.Name
	}
	if n := strings.TrimSpace(s.Info.Hostname); n != "" {
		return n
	}
	id := s.ID
	if len(id) > 8 {
		id = id[len(id)-8:]
	}
	return "设备 " + id
}
func (b *liveBindings) profilePath(pin string) string {
	return b.path + ".device-" + strings.ToLower(pin) + ".json"
}
func (b *liveBindings) loadProfiles(slots []pinEntry) {
	for i, s := range slots {
		if *s.Pin == "" {
			continue
		}
		var profile deviceProfile
		raw, err := os.ReadFile(b.profilePath(*s.Pin))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || json.Unmarshal(raw, &profile) != nil {
			log.Printf("cannot load device profile for %s", s.ID)
			continue
		}
		slots[i].deviceProfile = profile
	}
}
func (b *liveBindings) saveProfile(slot *pinEntry, next deviceProfile) error {
	if next == slot.deviceProfile {
		return nil
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = publishFile(b.profilePath(*slot.Pin), raw); err != nil {
		return err
	}
	slot.deviceProfile = next
	return nil
}
func (b *liveBindings) rename(id, owner, pin, name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, s := range b.snapshot.Devices {
		if s.ID == id && owner != "" && owner == s.Owner && pin != "" && pin == *s.Pin {
			next := s.deviceProfile
			if strings.TrimSpace(name) == s.displayName() {
				return nil
			}
			next.Name = strings.TrimSpace(name)
			return b.saveProfile(&b.snapshot.Devices[i], next)
		}
	}
	return errors.New("device changed or not owned")
}
func (b *liveBindings) report(p transport.Principal, info deviceinfo.Info) error {
	if info == (deviceinfo.Info{}) {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	fp := hex.EncodeToString(p[:])
	for i, s := range b.snapshot.Devices {
		if strings.EqualFold(*s.Pin, fp) {
			next := s.deviceProfile
			next.Info = info
			return b.saveProfile(&b.snapshot.Devices[i], next)
		}
	}
	return errors.New("device credential no longer active")
}
