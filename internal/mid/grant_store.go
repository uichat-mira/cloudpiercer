package mid

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

// The MID application bearer is required for online revalidation. Encrypt
// the grant snapshot at rest with an instance-local key; never persist a
// raw delegated access/refresh token. Upstream credentials and rotation markers are encrypted.
type grantRecord struct {
	ID, ClientID, Subject, Session               string
	PATName                                      string
	PATDays                                      int
	LastUsed                                     time.Time
	ExpiresAt, AccessExpiry                      time.Time
	MIDRefresh                                   string
	MIDRefreshExpiry, MIDAbsolute, RefreshExpiry time.Time
	ServiceRevision                              int64
	RefreshPending                               bool
	Pins                                         map[string][32]byte
	Access, Refresh                              [32]byte
	Spent                                        [][32]byte
}
type grantStore struct {
	path string
	aead cipher.AEAD
	aad  []byte
}

func privateRead(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || secretfile.CheckPrivate(path) != nil || info.Size() > limit {
		return nil, errors.New("invalid private OAuth state file")
	}
	return os.ReadFile(path)
}

// NewPersistentBroker is the account-owned production mode. Unredeemed
// authorization codes and browser sessions remain ephemeral.
func NewPersistentBroker(a *Application, policy DelegationPolicy, clientPath string) (*Broker, error) {
	if policy.Snapshot == nil || policy.Restore == nil {
		return nil, errors.New("durable device snapshot policy required")
	}
	b, err := NewDurableBroker(a, policy, clientPath)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(clientPath)
	path, keyPath := filepath.Join(dir, "oauth-grants.bin"), filepath.Join(dir, "oauth-grants.key")
	key, err := privateRead(keyPath, 32)
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
			return nil, errors.New("OAuth grant encryption key unavailable")
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		if err = secretfile.Write(keyPath, key); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("invalid OAuth grant key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	b.grantStore = &grantStore{path: path, aead: aead, aad: []byte("cloudpiercer-grants-v1\x00" + a.origin + "\x00" + a.appID)}
	data, err := privateRead(path, 32<<20)
	if errors.Is(err, os.ErrNotExist) {
		return b, b.saveGrantChange(nil, nil)
	}
	if err != nil {
		return nil, err
	}
	raw, err := aead.Open(nil, nil, data, b.grantStore.aad)
	if err != nil {
		return nil, errors.New("OAuth grant state authentication failed")
	}
	var records []grantRecord
	if json.Unmarshal(raw, &records) != nil || len(records) > maxGrants {
		return nil, errors.New("invalid OAuth grant state")
	}
	now := time.Now()
	ids := map[string]bool{}
	hashes := map[[32]byte]bool{}
	for _, r := range records {
		login := Login{Subject: r.Subject, ExpiresAt: r.ExpiresAt, token: r.Session, refresh: r.MIDRefresh, refreshExpiresAt: r.MIDRefreshExpiry, refreshAbsoluteExpiresAt: r.MIDAbsolute, serviceRevision: r.ServiceRevision}
		deadline := login.deadline()
		isPAT := r.PATName != ""
		if isPAT {
			deadline = minTime(deadline, r.AccessExpiry)
		}
		if !r.RefreshExpiry.IsZero() {
			deadline = minTime(deadline, r.RefreshExpiry)
		}
		if !deadline.After(now) {
			continue
		}
		c := b.clients[r.ClientID]
		if c != nil && !c.refresh && !r.AccessExpiry.After(now) {
			continue
		}
		if !challengePattern.MatchString(r.ID) || ids[r.ID] || !identity(r.Subject) ||
			!appTokenPattern.MatchString(r.Session) || r.ExpiresAt.After(now.Add(3601*time.Second)) ||
			r.AccessExpiry.IsZero() || len(r.Pins) == 0 ||
			r.Access == ([32]byte{}) || (r.RefreshPending && login.refresh == "") {
			return nil, errors.New("invalid stored OAuth grant")
		}
		if isPAT {
			if r.ClientID != "" || !validPATName(r.PATName) || !validPATDays(r.PATDays) ||
				r.AccessExpiry.After(login.absoluteDeadline()) || login.refresh == "" ||
				!validLongLogin(login) || login.serviceRevision < 1 || r.Refresh != ([32]byte{}) ||
				len(r.Spent) != 0 || !r.RefreshExpiry.IsZero() || r.LastUsed.After(now.Add(time.Minute)) {
				return nil, errors.New("invalid stored personal access grant")
			}
		} else if c == nil || r.PATDays != 0 || r.LastUsed.After(now.Add(time.Minute)) || r.AccessExpiry.After(deadline) ||
			c.refresh != (r.Refresh != ([32]byte{})) ||
			(login.refresh != "" && (!c.refresh || !validLongLogin(login) || login.serviceRevision < 1)) {
			return nil, errors.New("invalid stored OAuth grant")
		}
		keys := append([][32]byte{r.Access}, r.Spent...)
		if c != nil && c.refresh {
			keys = append(keys, r.Refresh)
		}
		for _, h := range keys {
			if h == ([32]byte{}) || hashes[h] {
				return nil, errors.New("duplicate OAuth token digest")
			}
			hashes[h] = true
		}
		ids[r.ID] = true
		h := policy.Restore(r.Subject, r.Pins)
		if h == nil {
			return nil, errors.New("invalid stored OAuth device snapshot")
		}
		absolute := login.absoluteDeadline()
		if isPAT {
			absolute = minTime(absolute, r.AccessExpiry)
		}
		ctx, cancel := context.WithDeadline(context.Background(), absolute)
		g := &grant{id: r.ID, patName: r.PATName, patDays: r.PATDays, lastUsed: r.LastUsed, pins: r.Pins, client: c, login: login, handler: h, ctx: ctx, cancel: cancel, access: r.Access, refresh: r.Refresh, accessExpiry: r.AccessExpiry, spent: r.Spent, refreshExpiry: r.RefreshExpiry, refreshPending: r.RefreshPending}
		b.grants[g] = true
		b.access[g.access] = g
		if c != nil && c.refresh {
			b.refresh[g.refresh] = g
		}
		for _, h := range g.spent {
			b.spentRefresh[h] = g
		}
	}
	if err := b.saveGrantChange(nil, nil); err != nil {
		return nil, err
	}
	return b, nil
}

// Called under b.mu, or at startup. The durable snapshot is committed before
// publication; failed writes do not acknowledge rotation or revocation.
func (b *Broker) saveGrantChange(old, next *grant) error {
	s := b.grantStore
	if s == nil {
		return nil
	}
	records := make([]grantRecord, 0, len(b.grants))
	add := func(g *grant) {
		if g == nil || g.access == ([32]byte{}) || !g.deadline().After(time.Now()) || g.ctx.Err() != nil {
			return
		}
		clientID := ""
		if g.client != nil {
			clientID = g.client.id
		}
		records = append(records, grantRecord{ID: g.id, ClientID: clientID, PATName: g.patName, PATDays: g.patDays, LastUsed: g.lastUsed, Subject: g.login.Subject, Session: g.login.token, ExpiresAt: g.login.ExpiresAt, AccessExpiry: g.accessExpiry, MIDRefresh: g.login.refresh, MIDRefreshExpiry: g.login.refreshExpiresAt, MIDAbsolute: g.login.refreshAbsoluteExpiresAt, ServiceRevision: g.login.serviceRevision, RefreshExpiry: g.refreshExpiry, RefreshPending: g.refreshPending, Pins: g.pins, Access: g.access, Refresh: g.refresh, Spent: g.spent})
	}
	for g := range b.grants {
		if g != old {
			add(g)
		}
	}
	add(next)
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	sealed := s.aead.Seal(nil, nil, raw, s.aad)
	if len(sealed) > 32<<20 {
		return errors.New("OAuth grant store capacity exceeded")
	}
	return secretfile.Write(s.path, sealed)
}
