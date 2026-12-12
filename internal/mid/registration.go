package mid

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

// Registration is only consumed by the instance-local Owner controller.
// Never use this secret as an OAuth or MCP credential.
type Registration struct {
	AppID, Origin, MIDOrigin string
}

func (a *Application) Registration() Registration {
	return Registration{a.appID, a.origin, a.authOrigin}
}

func validRegistrationSecret(s string) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

// BindRegistrationFile enables rotation in-place on the single canonical
// file used by loadMID. Resolve the deployment's legacy symlink once.
func (a *Application) BindRegistrationFile(path string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("Owner registration secret requires a private regular file")
	}
	s, err := ReadConfigFile(path)
	if err != nil || !validRegistrationSecret(strings.TrimSpace(string(s))) {
		return errors.New("invalid registration secret file")
	}
	digest := sha256.Sum256([]byte(strings.TrimSpace(string(s))))
	if subtle.ConstantTimeCompare(digest[:], a.secret[:]) != 1 {
		return errors.New("registration secret changed at startup")
	}
	a.registrationFile = path
	return nil
}

func (a *Application) RegistrationSecret() (string, error) {
	a.registrationMu.Lock()
	defer a.registrationMu.Unlock()
	return a.registrationSecret()
}

func (a *Application) registrationSecret() (string, error) {
	if a.registrationFile == "" {
		return "", errors.New("Owner registration storage unavailable")
	}
	b, err := ReadConfigFile(a.registrationFile)
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if !validRegistrationSecret(s) {
		return "", errors.New("invalid registration secret")
	}
	return s, nil
}

func (a *Application) registrationMatches(secret string) bool {
	a.registrationMu.Lock()
	defer a.registrationMu.Unlock()
	expected := a.secret
	if a.registrationFile != "" {
		s, err := a.registrationSecret()
		if err != nil {
			return false
		}
		expected = sha256.Sum256([]byte(s))
	}
	digest := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(digest[:], expected[:]) == 1
}

func (a *Application) RotateRegistrationSecret() (string, error) {
	a.registrationMu.Lock()
	defer a.registrationMu.Unlock()
	if _, err := a.registrationSecret(); err != nil {
		return "", err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	s := base64.RawURLEncoding.EncodeToString(raw[:])
	if err := secretfile.Write(a.registrationFile, []byte(s+"\n")); err != nil {
		return "", err
	}
	return s, nil
}
