// Package localaccount owns instance-local credentials. Device ownership
// always uses a generated subject, never a username or an administrator ID.
package localaccount

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

func ValidPassword(p string) bool { return len(p) >= 12 && len(p) <= 200 }
func Digest(p string, salt []byte) []byte {
	v, err := pbkdf2.Key(sha256.New, p, salt, 600000, 32)
	if err != nil {
		panic(err)
	}
	return v
}

type User struct {
	ID, Name string
	Disabled bool
}
type record struct {
	User
	Version    string
	Salt, Hash []byte
}
type state struct {
	Registration bool
	Users        map[string]record
}
type Store struct {
	mu   sync.RWMutex
	path string
	data state
}

var ErrDenied = errors.New("account operation declined")

func validName(name string) bool {
	return name != "" && len(name) <= 128 && utf8.ValidString(name) && strings.IndexFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-", r)
	}) < 0
}
func Open(dir string) (*Store, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() || secretfile.CheckPrivate(dir) != nil {
		return nil, errors.New("private account directory required")
	}
	s := &Store{path: filepath.Join(dir, "users.json"), data: state{Users: map[string]record{}}}
	fi, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, s.save(s.data)
	}
	if err != nil || !fi.Mode().IsRegular() || secretfile.CheckPrivate(s.path) != nil {
		return nil, errors.New("invalid account file")
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	var d state
	if json.Unmarshal(raw, &d) != nil || d.Users == nil {
		return nil, errors.New("invalid account data")
	}
	names := map[string]bool{}
	for id, r := range d.Users {
		k := strings.ToLower(r.Name)
		if r.ID != id || !strings.HasPrefix(id, "local-") || len(id) > 128 || !validName(r.Name) || names[k] || r.Version == "" || len(r.Salt) != 32 || len(r.Hash) != 32 {
			return nil, errors.New("invalid account record")
		}
		names[k] = true
	}
	s.data = d
	return s, nil
}
func (s *Store) save(next state) error {
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = secretfile.Write(s.path, raw); err != nil {
		return err
	}
	s.data = next
	return nil
}
func (s *Store) List() ([]User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	users := make([]User, 0, len(s.data.Users))
	for _, r := range s.data.Users {
		users = append(users, r.User)
	}
	return users, s.data.Registration
}
func (s *Store) RegistrationOpen() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.Registration
}
func (s *Store) SetRegistration(open bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.data
	d.Registration = open
	return s.save(d)
}
func (s *Store) put(r record) error {
	d := s.data
	d.Users = maps.Clone(d.Users)
	d.Users[r.ID] = r
	return s.save(d)
}
func (r *record) setPassword(p string) {
	r.Salt = make([]byte, 32)
	rand.Read(r.Salt)
	r.Hash = Digest(p, r.Salt)
	r.Version = rand.Text()
}
func (s *Store) Create(name, password string, admin bool) error {
	if !validName(name) || !ValidPassword(password) {
		return ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !admin && !s.data.Registration {
		return ErrDenied
	}
	for _, r := range s.data.Users {
		if strings.ToLower(name) == strings.ToLower(r.Name) {
			return ErrDenied
		}
	}
	r := record{User: User{ID: "local-" + rand.Text(), Name: name}}
	r.setPassword(password)
	return s.put(r)
}
func (s *Store) Authenticate(name, password string) (User, string, error) {
	if !ValidPassword(password) || !validName(name) {
		return User{}, "", ErrDenied
	}
	s.mu.RLock()
	var r record
	for _, v := range s.data.Users {
		if strings.ToLower(v.Name) == strings.ToLower(name) {
			r = v
			break
		}
	}
	s.mu.RUnlock()
	hash := Digest(password, r.Salt)
	if subtle.ConstantTimeCompare(hash, r.Hash) != 1 || r.Disabled || r.ID == "" {
		return User{}, "", ErrDenied
	}
	return r.User, r.Version, nil
}
func (s *Store) Active(id string) (User, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r := s.data.Users[id]
	if r.Disabled {
		return User{}, ""
	}
	return r.User, r.Version
}
func (s *Store) Disable(id string, disabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.data.Users[id]
	if !ok {
		return ErrDenied
	}
	if r.Disabled == disabled {
		return nil
	}
	r.Disabled = disabled
	r.Version = rand.Text()
	return s.put(r)
}
func (s *Store) Password(id, current, next string, admin bool) error {
	if !ValidPassword(next) {
		return ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.data.Users[id]
	if !ok {
		return ErrDenied
	}
	if !admin && (r.Disabled || !ValidPassword(current) || subtle.ConstantTimeCompare(Digest(current, r.Salt), r.Hash) != 1) {
		return ErrDenied
	}
	r.setPassword(next)
	return s.put(r)
}
