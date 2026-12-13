package main

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/mid"
)

var pairID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")

func exclusivePEM(path, kind string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if err = pem.Encode(f, &pem.Block{Type: kind, Bytes: data}); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
func readPEM(path, kind string) ([]byte, error) {
	raw, err := mid.ReadConfigFile(path)
	if err != nil {
		return nil, err
	}
	p, rest := pem.Decode(raw)
	if p == nil || p.Type != kind || strings.TrimSpace(string(rest)) != "" {
		return nil, errors.New("unexpected PEM content")
	}
	return p.Bytes, nil
}

// Keep the private key on the controlled computer. Only the CSR and its
// independently compared SHA-256 fingerprint leave the computer.
func pairRequest(args []string) error {
	f := flag.NewFlagSet("pair-request", flag.ContinueOnError)
	id := f.String("id", "", "configured device slot")
	dir := f.String("dir", "", "new private credential directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !pairID.MatchString(*id) || !filepath.IsAbs(*dir) {
		return errors.New("valid id and new absolute directory required")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: *id}}, key)
	if err != nil {
		return err
	}
	if err := createPrivateDir(*dir); err != nil {
		return err
	}
	if err := exclusivePEM(filepath.Join(*dir, "device.key"), "PRIVATE KEY", der, 0600); err != nil {
		return err
	}
	if err := exclusivePEM(filepath.Join(*dir, "device.csr"), "CERTIFICATE REQUEST", csr, 0600); err != nil {
		return err
	}
	fmt.Printf("Device %s request SHA-256: %x\n", *id, sha256.Sum256(csr))
	return nil
}

// Offline approval uses an existing trusted CA. Do not put its private key
// on the public service or transmit it to a device. Check the fingerprint on
// the actual requesting computer, not merely in the submitted file.
func pairApprove(args []string) error {
	f := flag.NewFlagSet("pair-approve", flag.ContinueOnError)
	id := f.String("id", "", "approved device slot")
	req := f.String("csr", "", "request file")
	fingerprint := f.String("fingerprint", "", "independently verified CSR SHA-256")
	ca := f.String("ca", "", "trusted CA certificate")
	key := f.String("ca-key", "", "offline PKCS#8 CA private key")
	out := f.String("out", "", "new signed device certificate file")
	days := f.Int("days", 30, "certificate lifetime in days (1-90)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !pairID.MatchString(*id) || *out == "" || *days < 1 || *days > 90 {
		return errors.New("valid device id, output and lifetime required")
	}
	csrDER, err := readPEM(*req, "CERTIFICATE REQUEST")
	if err != nil {
		return err
	}
	digest := sha256.Sum256(csrDER)
	expected, err := hex.DecodeString(*fingerprint)
	if err != nil || len(expected) != 32 || !strings.EqualFold(hex.EncodeToString(digest[:]), *fingerprint) {
		return errors.New("CSR fingerprint mismatch")
	}
	csr, err := x509.ParseCertificateRequest(csrDER)
	if err != nil || csr.CheckSignature() != nil || csr.Subject.CommonName != *id {
		return errors.New("invalid CSR proof or device identity")
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return errors.New("P-256 device key required")
	}
	caDER, err := readPEM(*ca, "CERTIFICATE")
	if err != nil {
		return err
	}
	parent, err := x509.ParseCertificate(caDER)
	if err != nil || !parent.IsCA || parent.KeyUsage&x509.KeyUsageCertSign == 0 {
		return errors.New("invalid signing CA")
	}
	keyDER, err := readPEM(*key, "PRIVATE KEY")
	if err != nil {
		return err
	}
	raw, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		return err
	}
	signer, ok := raw.(crypto.Signer)
	if !ok {
		return errors.New("invalid CA signer")
	}
	expectedKey, e := x509.MarshalPKIXPublicKey(parent.PublicKey)
	actualKey, e2 := x509.MarshalPKIXPublicKey(signer.Public())
	if e != nil || e2 != nil || !bytes.Equal(expectedKey, actualKey) {
		return errors.New("CA key mismatch")
	}
	signed, err := issueDeviceLeaf(parent, signer, csr, *id, time.Duration(*days)*24*time.Hour)
	if err != nil {
		return err
	}

	if err := exclusivePEM(*out, "CERTIFICATE", signed, 0600); err != nil {
		return err
	}
	fmt.Printf("Approved device %s leaf pin: %x\n", *id, sha256.Sum256(signed))
	return nil
}

// Shared by offline approval and an explicitly configured dedicated device
// issuer. Only the requested slot identity and public key are copied.
func issueDeviceLeaf(parent *x509.Certificate, signer crypto.Signer, csr *x509.CertificateRequest, id string, ttl time.Duration) ([]byte, error) {
	now := time.Now()
	expiry := now.Add(ttl)
	if now.Before(parent.NotBefore) || !expiry.Before(parent.NotAfter) {
		return nil, errors.New("requested lifetime exceeds CA validity")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	serial.Add(serial, big.NewInt(1))
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: id}, NotBefore: now.Add(-time.Minute), NotAfter: expiry, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true}
	return x509.CreateCertificate(rand.Reader, cert, parent, csr.PublicKey, signer)
}
