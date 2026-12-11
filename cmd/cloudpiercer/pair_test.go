package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
)

func TestPairRequestApprovalAndSnapshot(t *testing.T) {
	root := t.TempDir()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "isolated pairing test CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(100 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	caPath, keyPath := filepath.Join(root, "ca.pem"), filepath.Join(root, "ca.key")
	kd, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := exclusivePEM(caPath, "CERTIFICATE", der, 0600); err != nil {
		t.Fatal(err)
	}
	if err := exclusivePEM(keyPath, "PRIVATE KEY", kd, 0600); err != nil {
		t.Fatal(err)
	}
	// The test CA parsed from actual DER is used for certificate verification.
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	issue := func(name string) transport.Principal {
		t.Helper()
		dir := filepath.Join(root, name)
		args := []string{"-id", "mac", "-dir", dir}
		if err := pairRequest(args); err != nil {
			t.Fatal(err)
		}
		if err := pairRequest(args); err == nil {
			t.Fatal("request overwrote existing directory")
		}
		req, cert := filepath.Join(dir, "device.csr"), filepath.Join(dir, "device.pem")
		csr, err := readPEM(req, "CERTIFICATE REQUEST")
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(csr)
		approval := []string{"-id", "mac", "-csr", req, "-fingerprint", hex.EncodeToString(hash[:]), "-ca", caPath, "-ca-key", keyPath, "-out", cert}
		bad := append([]string(nil), approval...)
		bad[5] = strings.Repeat("0", 64)
		if err := pairApprove(bad); err == nil {
			t.Fatal("unverified CSR approved")
		}
		bad = append([]string(nil), approval...)
		bad[1] = "other"
		if err := pairApprove(bad); err == nil {
			t.Fatal("mismatched device approved")
		}
		if err := pairApprove(approval); err != nil {
			t.Fatal(err)
		}
		if err := pairApprove(approval); err == nil {
			t.Fatal("certificate overwritten")
		}
		pair, err := tls.LoadX509KeyPair(cert, filepath.Join(dir, "device.key"))
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
			t.Fatal(err)
		}
		if leaf.IsCA || leaf.Subject.CommonName != "mac" {
			t.Fatal("invalid leaf authority")
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
			t.Fatal("device certificate accepted as server")
		}
		return sha256.Sum256(pair.Certificate[0])
	}
	a, b := issue("first"), issue("replacement")
	if a == b {
		t.Fatal("replacement did not change key/certificate")
	}
	reg, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "mac"}, {ID: "other"}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("Bearer test")), Devices: []string{"mac"}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "bindings.json")
	set := func(mac, other, retired string) {
		t.Helper()
		data := fmt.Sprintf(`{"devices":[{"id":"mac","pin":"%s"},{"id":"other","pin":"%s"}],"retired":[%s]}`, mac, other, retired)
		if err := os.WriteFile(path+".tmp", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			t.Fatal(err)
		}
	}
	set(fmt.Sprintf("%x", a), "", "")
	bindings, err := newLiveBindings(path, reg)
	if err != nil {
		t.Fatal(err)
	}
	var retired []transport.Principal
	reload := func() error { return bindings.reload(func(p transport.Principal) { retired = append(retired, p) }) }
	ha := fmt.Sprintf(`{"id":"mac","pin":"%x"}`, a)
	hb := fmt.Sprintf(`{"id":"mac","pin":"%x"}`, b)
	set(fmt.Sprintf("%x", b), "", ha)
	if err := reload(); err != nil || len(retired) != 1 || retired[0] != a {
		t.Fatalf("rotation: %v %v", retired, err)
	}
	set("", fmt.Sprintf("%x", a), ha)
	if err := reload(); err == nil {
		t.Fatal("retired credential moved to another device")
	}
	set(fmt.Sprintf("%x", b), fmt.Sprintf("%x", b), ha)
	if err := reload(); err == nil {
		t.Fatal("duplicate credential accepted")
	}
	set("", "", ha+","+hb)
	if err := reload(); err != nil || len(retired) != 2 || retired[1] != b {
		t.Fatalf("revoke: %v %v", retired, err)
	}
	set(fmt.Sprintf("%x", a), "", ha+","+hb)
	if err := reload(); err == nil {
		t.Fatal("retired credential resurrected")
	}
	if len(retired) != 2 {
		t.Fatal("rejected snapshot changed active bindings")
	}
	// Startup requires a valid authoritative snapshot.
	if err := os.WriteFile(path, []byte(`{"devices":[{"id":"mac"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newLiveBindings(path, reg); err == nil {
		t.Fatal("partial snapshot accepted")
	}
}

func TestBindingSnapshotRetirementSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bindings.json")
	a := sha256.Sum256([]byte("retired fixture"))
	b := sha256.Sum256([]byte("replacement fixture"))
	history := fmt.Sprintf(`{"id":"mac","pin":"%x"}`, a)
	set := func(active, other, retired string) {
		t.Helper()
		data := fmt.Sprintf(`{"devices":[{"id":"mac","pin":"%s"},{"id":"other","pin":"%s"}],"retired":[%s]}`, active, other, retired)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	registry := func() *gateway.Registry {
		t.Helper()
		r, err := gateway.NewRegistry([]gateway.DeviceBinding{{ID: "mac"}, {ID: "other"}}, []gateway.ConsumerGrant{{TokenHash: sha256.Sum256([]byte("fixture")), Devices: []string{"mac"}}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	set(fmt.Sprintf("%x", a), "", "")
	live, err := newLiveBindings(path, registry())
	if err != nil {
		t.Fatal(err)
	}
	var disconnected []transport.Principal
	reload := func() error {
		return live.reload(func(p transport.Principal) { disconnected = append(disconnected, p) })
	}
	set(fmt.Sprintf("%x", b), "", "")
	if err := reload(); err == nil || len(disconnected) != 0 {
		t.Fatal("rotation without retirement accepted")
	}
	set(fmt.Sprintf("%x", b), "", history)
	if err := reload(); err != nil || len(disconnected) != 1 || disconnected[0] != a {
		t.Fatal("rotation not applied", err)
	}
	// Fresh registry, same persisted authority. No process-local history retained.
	live, err = newLiveBindings(path, registry())
	if err != nil {
		t.Fatal(err)
	}
	set(fmt.Sprintf("%x", a), "", history)
	if err := reload(); err == nil {
		t.Fatal("retired credential accepted after restart")
	}
	if _, err := newLiveBindings(path, registry()); err == nil {
		t.Fatal("contradictory snapshot accepted at startup")
	}
	set(fmt.Sprintf("%x", b), "", "")
	if err := reload(); err == nil {
		t.Fatal("retired ledger truncated")
	}
	set(fmt.Sprintf("%x", b), fmt.Sprintf("%x", a), history)
	if err := reload(); err == nil {
		t.Fatal("retired credential moved to another slot")
	}
	if len(disconnected) != 1 {
		t.Fatal("rejected snapshots disconnected active device")
	}
	set(fmt.Sprintf("%x", b), "", history)
	if err := reload(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"devices":[{"id":"mac","pin":""},{"id":"other","pin":""}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newLiveBindings(path, registry()); err == nil {
		t.Fatal("legacy snapshot missing explicit ledger accepted")
	}
}
