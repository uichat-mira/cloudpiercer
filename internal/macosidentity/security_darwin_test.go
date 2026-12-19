package macosidentity

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/gofrs/flock"
)

// Experimental only. Keep the private signing SPI out of client builds.
type ref uintptr
type importParams struct {
	version, flags                            uint32
	pass, title, prompt, access, usage, attrs ref
}
type security struct {
	create                                        func(string, uint32, *byte, bool, ref, *ref) int32
	open                                          func(string, *ref) int32
	unlock                                        func(ref, uint32, *byte, bool) int32
	lock, remove                                  func(ref) int32
	interactive                                   func(bool) int32
	data                                          func(ref, *byte, int64) ref
	array                                         func(ref, *ref, int64, ref) ref
	dict                                          func(ref, *ref, *ref, int64, ref, ref) ref
	url                                           func(ref, *byte, int64, bool) ref
	release                                       func(ref)
	importKey                                     func(ref, ref, *uint32, *uint32, uint32, *importParams, ref, *ref) int32
	certificate                                   func(ref, ref) ref
	add                                           func(ref, ref) int32
	identity                                      func(ref, ref, *ref) int32
	staticCode                                    func(ref, uint32, *ref) int32
	signer                                        func(ref, uint32, *ref) int32
	sign                                          func(ref, ref, uint32) int32
	permanent, sensitive, canSign, signerIdentity ref
}

func loadSecurity() (*security, error) {
	s := new(security)
	for _, framework := range []struct {
		name    string
		symbols map[string]any
	}{
		{"CoreFoundation", map[string]any{
			"CFDataCreate":       &s.data,
			"CFArrayCreate":      &s.array,
			"CFDictionaryCreate": &s.dict,
			"CFURLCreateFromFileSystemRepresentation": &s.url,
			"CFRelease": &s.release,
		}},
		{"Security", map[string]any{
			"SecKeychainCreate":                    &s.create,
			"SecKeychainOpen":                      &s.open,
			"SecKeychainUnlock":                    &s.unlock,
			"SecKeychainLock":                      &s.lock,
			"SecKeychainDelete":                    &s.remove,
			"SecKeychainSetUserInteractionAllowed": &s.interactive,
			"SecItemImport":                        &s.importKey,
			"SecCertificateCreateWithData":         &s.certificate,
			"SecCertificateAddToKeychain":          &s.add,
			"SecIdentityCreateWithCertificate":     &s.identity,
			"SecStaticCodeCreateWithPath":          &s.staticCode,
			"SecCodeSignerCreate":                  &s.signer,
			"SecCodeSignerAddSignature":            &s.sign,
			"kSecAttrIsPermanent":                  &s.permanent,
			"kSecAttrIsSensitive":                  &s.sensitive,
			"kSecAttrCanSign":                      &s.canSign,
			"kSecCodeSignerIdentity":               &s.signerIdentity,
		}},
	} {
		lib, err := purego.Dlopen("/System/Library/Frameworks/"+framework.name+".framework/"+framework.name, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return nil, err
		}
		for name, dst := range framework.symbols {
			ptr, err := purego.Dlsym(lib, name)
			if err != nil {
				return nil, fmt.Errorf("unsupported system: %s: %w", name, err)
			}
			if constant, ok := dst.(*ref); ok {
				// dlsym returns the address of a CFStringRef global.
				*constant = **(**ref)(unsafe.Pointer(&ptr))
			} else {
				purego.RegisterFunc(dst, ptr)
			}
		}
	}
	return s, status("disable interaction", s.interactive(false))
}

func status(op string, n int32) error {
	if n != 0 {
		return fmt.Errorf("%s: OSStatus %d", op, n)
	}
	return nil
}

// The test driver supplies a random password over a pipe. No login keychain
// access, system trust changes, password arguments or plaintext key files.
func (s *security) acquire(dir string, password []byte, init bool) (ref, error) {
	l := flock.New(filepath.Join(dir, "create.lock"))
	if err := l.Lock(); err != nil {
		return 0, err
	}
	defer l.Unlock()
	path := filepath.Join(dir, "probe.keychain-db")
	pin := filepath.Join(dir, "identity.der")
	der, err := os.ReadFile(pin)
	var kc ref
	if errors.Is(err, os.ErrNotExist) && init {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return 0, errors.New("missing identity pin; refusing to replace keychain")
		}
		if err := status("create", s.create(path, uint32(len(password)), &password[0], false, 0, &kc)); err != nil {
			return 0, err
		}
		defer s.release(kc)
		der, err = s.generate(kc)
		if err != nil {
			return 0, err
		}
		if err := os.WriteFile(pin, der, 0600); err != nil {
			return 0, err
		}
	} else {
		if err != nil {
			return 0, fmt.Errorf("identity pin: %w", err)
		}
		if _, err := os.Lstat(path); err != nil {
			return 0, fmt.Errorf("missing keychain: %w", err)
		}
		if err := status("open", s.open(path, &kc)); err != nil {
			return 0, err
		}
		defer s.release(kc)
		if err := status("unlock", s.unlock(kc, uint32(len(password)), &password[0], true)); err != nil {
			return 0, err
		}
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return 0, err
	}
	if time.Now().Before(cert.NotBefore) || time.Now().After(cert.NotAfter) {
		return 0, errors.New("signing identity outside validity period")
	}
	c := s.cert(der)
	if c == 0 {
		return 0, errors.New("invalid certificate")
	}
	defer s.release(c)
	var id ref
	err = status("load identity", s.identity(kc, c, &id))
	return id, err
}

func (s *security) cert(der []byte) ref {
	d := s.data(0, &der[0], int64(len(der)))
	defer s.release(d)
	return s.certificate(0, d)
}

func (s *security) generate(kc ref) ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Cloudpiercer isolated test"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	raw := x509.MarshalPKCS1PrivateKey(key)
	defer clear(raw)
	d := s.data(0, &raw[0], int64(len(raw)))
	defer s.release(d)
	attrs := []ref{s.permanent, s.sensitive}
	params := importParams{usage: s.array(0, &s.canSign, 1, 0), attrs: s.array(0, &attrs[0], 2, 0)}
	defer s.release(params.usage)
	defer s.release(params.attrs)
	format, kind := uint32(1), uint32(1) // kSecFormatOpenSSL, kSecItemTypePrivateKey
	if err := status("import", s.importKey(d, 0, &format, &kind, 0, &params, kc, nil)); err != nil {
		return nil, err
	}
	c := s.cert(der)
	if c == 0 {
		return nil, errors.New("certificate creation failed")
	}
	defer s.release(c)
	return der, status("add certificate", s.add(c, kc))
}
