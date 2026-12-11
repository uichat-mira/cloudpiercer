package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

// The operator-owned file is the sole live pin snapshot; account and tool
// authorization remain in the registry configuration. No public admin API.
type liveBindings struct {
	path     string
	registry *gateway.Registry
	applied  [32]byte
}

func newLiveBindings(path string, r *gateway.Registry) (*liveBindings, error) {
	b := &liveBindings{path: path, registry: r}
	if err := b.reload(func(transport.Principal) {}); err != nil {
		return nil, err
	}
	return b, nil
}
func (b *liveBindings) reload(disconnect func(transport.Principal)) error {
	data, err := mid.ReadConfigFile(b.path)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if digest == b.applied {
		return nil
	}
	var snapshot struct {
		Devices []struct {
			ID  string  `json:"id"`
			Pin *string `json:"pin"`
		} `json:"devices"`
		Retired *[]struct {
			ID  string `json:"id"`
			Pin string `json:"pin"`
		} `json:"retired"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&snapshot); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("invalid trailing pin snapshot")
	}
	bindings := make([]gateway.DeviceBinding, 0, len(snapshot.Devices))
	for _, v := range snapshot.Devices {
		if v.Pin == nil {
			return errors.New("explicit pin or empty pin required")
		}
		p, err := parseOptionalPin(*v.Pin)
		if err != nil {
			return err
		}
		bindings = append(bindings, gateway.DeviceBinding{ID: v.ID, Principal: p})
	}
	if snapshot.Retired == nil {
		return errors.New("explicit retired credential ledger required")
	}
	history := make([]gateway.DeviceBinding, 0, len(*snapshot.Retired))
	for _, v := range *snapshot.Retired {
		p, err := parsePin(v.Pin)
		if err != nil {
			return err
		}
		history = append(history, gateway.DeviceBinding{ID: v.ID, Principal: p})
	}
	retired, err := b.registry.ReplacePinSnapshot(bindings, history)
	if err != nil {
		return err
	}
	for _, p := range retired {
		disconnect(p)
	}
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
