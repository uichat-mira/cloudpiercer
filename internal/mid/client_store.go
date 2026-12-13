package mid

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

// DCR identity is independent of a user's temporary delegated grant.
// Persist only registration metadata and the client secret digest.
type clientRecord struct {
	ID, Name, Method, Kind string
	Redirects              []string
	Secret                 [32]byte
	Refresh                bool
	LastUsed               time.Time
}
type clientStore struct {
	Version       int
	Origin, AppID string
	Clients       []clientRecord
}

const durableClientLimit = 4096

func (b *Broker) loadClients(path string) error {
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || secretfile.CheckPrivate(filepath.Dir(path)) != nil {
		return errors.New("OAuth client store requires a private state directory")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		b.clientPath = path
		return b.saveClients()
	}
	if err != nil || !info.Mode().IsRegular() || secretfile.CheckPrivate(path) != nil || info.Size() > 128<<20 {
		return errors.New("invalid OAuth client store file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 128<<20))
	d.DisallowUnknownFields()
	var s clientStore
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || s.Version != 1 || s.Origin != b.app.origin || s.AppID != b.app.appID || len(s.Clients) > durableClientLimit {
		return errors.New("invalid OAuth client store")
	}
	for _, v := range s.Clients {
		if !strings.HasPrefix(v.ID, "cp_cl_") || !challengePattern.MatchString(strings.TrimPrefix(v.ID, "cp_cl_")) ||
			b.clients[v.ID] != nil || len(v.Name) > 160 || !slices.Contains([]string{"web", "native"}, v.Kind) ||
			!slices.Contains([]string{"none", "client_secret_basic", "client_secret_post"}, v.Method) ||
			(v.Kind == "native" && v.Method != "none") || (v.Method == "none") != (v.Secret == ([32]byte{})) ||
			len(v.Redirects) < 1 || len(v.Redirects) > 10 || v.LastUsed.IsZero() {
			return errors.New("invalid stored OAuth client")
		}
		for _, redirect := range v.Redirects {
			if !validRedirect(redirect, v.Kind) {
				return errors.New("invalid stored OAuth redirect")
			}
		}
		b.clients[v.ID] = &client{id: v.ID, name: v.Name, method: v.Method, kind: v.Kind, redirects: v.Redirects, secret: v.Secret, refresh: v.Refresh, lastUsed: v.LastUsed}
	}
	b.clientPath = path
	return nil
}

// Called under the broker mutex (or before publication at startup).
func (b *Broker) saveClients() error {
	if b.clientPath == "" {
		return nil
	}
	s := clientStore{Version: 1, Origin: b.app.origin, AppID: b.app.appID, Clients: make([]clientRecord, 0, len(b.clients))}
	for _, c := range b.clients {
		s.Clients = append(s.Clients, clientRecord{ID: c.id, Name: c.name, Method: c.method, Kind: c.kind, Redirects: c.redirects, Secret: c.secret, Refresh: c.refresh, LastUsed: c.lastUsed})
	}
	slices.SortFunc(s.Clients, func(a, b clientRecord) int { return strings.Compare(a.ID, b.ID) })
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return secretfile.Write(b.clientPath, raw)
}

// NewDurableBroker retains client registrations, not expired user sessions.
// Grant persistence is a separate lifecycle boundary.
func NewDurableBroker(a *Application, policy DelegationPolicy, path string) (*Broker, error) {
	b, err := NewBroker(a, policy)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, errors.New("OAuth client store path required")
	}
	if err = b.loadClients(path); err != nil {
		return nil, err
	}
	return b, nil
}
