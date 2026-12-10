package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func parsePin(value string) (transport.Principal, error) {
	var p transport.Principal
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != len(p) {
		return p, errors.New("device pin must be SHA-256 hex")
	}
	copy(p[:], raw)
	if p == (transport.Principal{}) {
		return p, errors.New("zero fingerprint is not a credential")
	}
	return p, nil
}

func parseOptionalPin(value string) (transport.Principal, error) {
	if value == "" {
		return transport.Principal{}, nil
	}
	return parsePin(value)
}

func loadRegistry(path, pin, tokenFile string) (*gateway.Registry, bool, error) {
	if path == "" {
		p, err := parsePin(pin)
		if err != nil {
			return nil, false, err
		}
		token, err := readToken(tokenFile)
		if err != nil {
			return nil, false, err
		}
		r, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "pilot", Principal: p}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer " + token)), Devices: []string{"pilot"}}})
		return r, true, err
	}
	if pin != "" || tokenFile != "" {
		return nil, false, errors.New("choose registry or legacy pilot flags")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, false, errors.New("registry must be a regular file at most 1 MiB")
	}
	var cfg struct {
		Devices []struct {
			ID  string `json:"id"`
			Pin string `json:"pin"`
		} `json:"devices"`
		Consumers []struct {
			TokenFile string   `json:"token_file"`
			Devices   []string `json:"devices"`
		} `json:"consumers"`
	}
	dec := json.NewDecoder(io.LimitReader(file, (1<<20)+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, false, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, false, errors.New("unexpected trailing registry content")
	}
	var devices []gateway.DeviceBinding
	for _, d := range cfg.Devices {
		p, err := parseOptionalPin(d.Pin)
		if err != nil {
			return nil, false, err
		}
		devices = append(devices, gateway.DeviceBinding{ID: d.ID, Principal: p})
	}
	var grants []gateway.ConsumerGrant
	for _, c := range cfg.Consumers {
		if strings.TrimSpace(c.TokenFile) == "" {
			return nil, false, errors.New("consumer token file required")
		}
		file := c.TokenFile
		if !filepath.IsAbs(file) {
			file = filepath.Join(filepath.Dir(path), file)
		}
		token, err := readToken(file)
		if err != nil {
			return nil, false, err
		}
		grants = append(grants, gateway.ConsumerGrant{TokenHash: sha256.Sum256([]byte("Bearer " + token)), Devices: c.Devices})
	}
	r, err := gateway.NewRegistry(devices, grants)
	return r, false, err
}
