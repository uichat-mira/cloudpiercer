package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
)

type pairedMetadata struct {
	Origin   string `json:"origin"`
	DeviceID string `json:"device_id"`
}

func pairOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("an exact HTTPS server origin is required")
	}
	return u.String(), nil
}

func pairPost(ctx context.Context, client *http.Client, endpoint string, body pairWireRequest, result any) (int, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if body.PollSecret == "" {
		req.Header.Set(deviceinfo.Header, deviceinfo.Local().Encode())
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 429 {
		return resp.StatusCode, fmt.Errorf("pairing rejected (HTTP %d)", resp.StatusCode)
	}
	d := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	d.DisallowUnknownFields()
	if err = d.Decode(result); err != nil {
		return resp.StatusCode, err
	}
	if d.Decode(new(any)) != io.EOF {
		return resp.StatusCode, errors.New("invalid pairing response")
	}
	return resp.StatusCode, nil
}

func pairClient(ctx context.Context, args []string) error {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	f := flag.NewFlagSet("pair", flag.ContinueOnError)
	origin := f.String("url", "", "HTTPS server origin")
	id := f.String("id", "", "device ID (omit for a new account-owned device; reuse the recorded ID for re-pairing)")
	dir := f.String("dir", "", "new absolute private pairing directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	base, err := pairOrigin(*origin)
	if err != nil {
		return err
	}
	if *id == "" {
		*id = "device-" + rand.Text()
	}
	if f.NArg() != 0 || !pairID.MatchString(*id) || !filepath.IsAbs(*dir) {
		return errors.New("valid id and new absolute directory required")
	}
	if err = createPrivateDir(*dir); err != nil {
		return err
	}
	stage := filepath.Join(*dir, ".pending")
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(stage)
			_ = os.Remove(*dir)
		}
	}()
	if err = pairRequest([]string{"-id", *id, "-dir", stage}); err != nil {
		return err
	}
	csr, err := readPEM(filepath.Join(stage, "device.csr"), "CERTIFICATE REQUEST")
	if err != nil {
		return err
	}
	wire := pairWireRequest{DeviceID: *id, CSR: csr}
	var t pairStartResponse
	status, err := pairPost(ctx, client, base+"/pair/start", wire, &t)
	if err != nil {
		return err
	}
	if status != 200 || t.VerificationURI != base+"/pair/verify" || len(t.UserCode) != 9 || len(t.PollSecret) < 26 || len(t.PollSecret) > 128 || t.ExpiresIn < 1 || t.ExpiresIn > 180 || t.Interval < 2 || t.Interval > 30 {
		return errors.New("invalid pairing ticket")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(t.ExpiresIn)*time.Second)
	defer cancel()
	fmt.Printf("Open %s and enter code %s. Compare the request fingerprint printed above.\n", t.VerificationURI, t.UserCode)
	wire.PollSecret = t.PollSecret
	interval := time.Duration(t.Interval) * time.Second
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var response pairPollResponse
		status, err = pairPost(ctx, client, base+"/pair/poll", wire, &response)
		if err != nil {
			return fmt.Errorf("pairing interrupted; do not retry an uncertain approval: %w", err)
		}
		if status == 429 && response.Status == "slow_down" {
			interval += 5 * time.Second
			continue
		}
		if status != 200 {
			return errors.New("unexpected pairing status")
		}
		if response.Status == "pending" {
			continue
		}
		if response.Status != "approved" {
			return errors.New("pairing not approved")
		}
		if err = savePair(stage, base, *id, response); err != nil {
			return err
		}
		if err = os.Rename(stage, filepath.Join(*dir, "credentials")); err != nil {
			return err
		}
		success = true
		fmt.Printf("Paired. Use cloudpiercer device -paired-dir %q with the existing local DC grant configuration.\n", *dir)
		return nil
	}
}

func savePair(dir, origin, id string, r pairPollResponse) error {
	if len(r.Certificate) == 0 || len(r.CA) == 0 {
		return errors.New("pairing credential missing")
	}
	key, err := os.ReadFile(filepath.Join(dir, "device.key"))
	if err != nil {
		return err
	}
	pair, err := tls.X509KeyPair(r.Certificate, key)
	if err != nil || len(pair.Certificate) != 2 {
		return errors.New("returned certificate chain or key mismatch")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.IsCA || leaf.Subject.CommonName != id || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		return errors.New("invalid returned device identity")
	}
	issuer, err := x509.ParseCertificate(pair.Certificate[1])
	if err != nil || !issuer.IsCA || !issuer.MaxPathLenZero || len(issuer.ExtKeyUsage) != 1 || issuer.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		return errors.New("invalid returned issuer")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(r.CA) {
		return errors.New("invalid returned transport roots")
	}
	intermediates := x509.NewCertPool()
	intermediates.AddCert(issuer)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return err
	}
	// Verify every PEM block in the returned CA bundle is a public CA cert.
	rest := r.CA
	for len(bytes.TrimSpace(rest)) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return errors.New("invalid transport CA bundle")
		}
		cert, e := x509.ParseCertificate(block.Bytes)
		if e != nil || !cert.IsCA {
			return errors.New("invalid transport CA")
		}
	}
	meta, err := json.Marshal(pairedMetadata{Origin: origin, DeviceID: id})
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{"device.pem": r.Certificate, "ca.pem": r.CA, "pair.json": meta} {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if _, err = f.Write(data); err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
	}
	return os.Remove(filepath.Join(dir, "device.csr"))
}

func loadPaired(dir string) (pairedMetadata, error) {
	if !filepath.IsAbs(dir) {
		return pairedMetadata{}, errors.New("absolute pairing directory required")
	}
	path := filepath.Join(dir, "credentials", "pair.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return pairedMetadata{}, err
	}
	var meta pairedMetadata
	if len(data) > 4096 || json.Unmarshal(data, &meta) != nil || !pairID.MatchString(meta.DeviceID) {
		return pairedMetadata{}, errors.New("invalid pairing metadata")
	}
	if _, err = pairOrigin(meta.Origin); err != nil {
		return pairedMetadata{}, err
	}
	return meta, nil
}
