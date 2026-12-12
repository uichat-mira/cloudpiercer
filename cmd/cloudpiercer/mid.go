package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
)

func loadMID(path, resource string, ownerEnabled ...bool) (*gateway.MIDRegistry, *mid.Application, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, nil, errors.New("MID config must be a regular bounded file")
	}
	var cfg struct {
		AppID         string `json:"app_id"`
		JWKSFile      string `json:"jwks_file"`
		AppSecretFile string `json:"app_secret_file"`
		AuthOrigin    string `json:"mid_origin"`
		Revision      int64  `json:"manifest_revision"`
		AccountOwned  bool   `json:"account_owned_devices"`
		Devices       []struct {
			ID  string `json:"id"`
			Pin string `json:"pin"`
		} `json:"devices"`
		ExternalConsumers []struct {
			Account string   `json:"account_id"`
			Devices []string `json:"devices"`
		} `json:"external_consumers"`
		Consumers []struct {
			Account string   `json:"account_id"`
			Device  string   `json:"mid_device_id"`
			Devices []string `json:"devices"`
		} `json:"consumers"`
	}
	dec := json.NewDecoder(io.LimitReader(f, (1<<20)+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, nil, errors.New("unexpected trailing MID config")
	}
	if cfg.JWKSFile == "" {
		return nil, nil, errors.New("trusted MID JWKS file required")
	}
	keyPath := cfg.JWKSFile
	if !filepath.IsAbs(keyPath) {
		keyPath = filepath.Join(filepath.Dir(path), keyPath)
	}
	jwks, err := mid.ReadConfigFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	v, err := mid.NewVerifier(cfg.AppID, resource, jwks)
	if err != nil {
		return nil, nil, err
	}
	var bindings []gateway.DeviceBinding
	for _, d := range cfg.Devices {
		pin, err := parseOptionalPin(d.Pin)
		if err != nil {
			return nil, nil, err
		}
		bindings = append(bindings, gateway.DeviceBinding{ID: d.ID, Principal: pin})
	}
	var grants []gateway.MIDGrant
	for _, c := range cfg.Consumers {
		grants = append(grants, gateway.MIDGrant{AccountID: c.Account, DeviceID: c.Device, Devices: c.Devices})
	}
	var registry *gateway.MIDRegistry
	if cfg.AccountOwned {
		if len(bindings) != 0 || len(grants) != 0 || len(cfg.ExternalConsumers) != 0 {
			return nil, nil, errors.New("account-owned mode excludes static device and consumer grants")
		}
		registry, err = gateway.NewOwnedMIDRegistry(v)
	} else {
		registry, err = gateway.NewMIDRegistry(bindings, grants, v)
	}
	if err != nil {
		return nil, nil, err
	}
	var external []gateway.ExternalGrant
	for _, c := range cfg.ExternalConsumers {
		external = append(external, gateway.ExternalGrant{AccountID: c.Account, Devices: c.Devices})
	}
	if err := registry.ConfigureExternal(external); err != nil {
		return nil, nil, err
	}
	if cfg.AppSecretFile == "" {
		return nil, nil, errors.New("MID app secret file required")
	}
	secretPath := cfg.AppSecretFile
	if !filepath.IsAbs(secretPath) {
		secretPath = filepath.Join(filepath.Dir(path), secretPath)
	}
	secret, err := mid.ReadConfigFile(secretPath)
	if err != nil {
		return nil, nil, err
	}
	accounts := map[string]bool{}
	for _, g := range grants {
		accounts[g.AccountID] = true
	}
	for _, g := range external {
		accounts[g.AccountID] = true
	}
	application, err := mid.NewApplication(cfg.AppID, strings.TrimSuffix(resource, "/mcp"), cfg.AuthOrigin, strings.TrimSpace(string(secret)), cfg.Revision, func(subject string) bool { return cfg.AccountOwned || accounts[subject] })
	if err != nil {
		return nil, nil, err
	}
	if len(ownerEnabled) > 0 && ownerEnabled[0] {
		if err := application.BindRegistrationFile(secretPath); err != nil {
			return nil, nil, err
		}
	}
	return registry, application, nil
}
