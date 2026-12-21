package mid

import (
	"errors"
	"slices"
	"strings"
	"time"
)

var ErrAuthorizationNotFound = errors.New("authorization not found")

// Authorization is the non-secret projection of the authoritative broker
// state for an already authenticated account. Client names are self-asserted.
type Authorization struct {
	ID, Client, Callback         string
	Kind, Status                 string
	LastUsed                     time.Time
	Days                         int
	Devices                      []string
	ExpiresAt, AbsoluteExpiresAt time.Time
}

func (b *Broker) Authorizations(subject string) []Authorization {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cleanup()
	out := []Authorization{}
	for g := range b.grants {
		if g.login.Subject != subject || g.access == ([32]byte{}) {
			continue
		}
		var devices []string
		if b.policy.AccountWide {
			devices = b.policy.Devices(subject)
		} else {
			for id := range g.pins {
				devices = append(devices, id)
			}
			slices.Sort(devices)
		}
		status := "issued"
		if g.refreshPending {
			status = "reauthorize"
		}
		if g.patName != "" {
			out = append(out, Authorization{ID: g.id, Client: g.patName, Kind: "pat", Status: status, Devices: devices, ExpiresAt: g.deadline(), AbsoluteExpiresAt: g.accessExpiry, LastUsed: g.lastUsed, Days: g.patDays})
			continue
		}
		name := g.client.name
		if name == "" {
			name = "未命名客户端"
		}
		expiry := g.deadline()
		if !g.client.refresh {
			expiry = g.accessExpiry
		}
		out = append(out, Authorization{ID: g.id, Client: name, Kind: "oauth", Status: status, AbsoluteExpiresAt: g.login.absoluteDeadline(), LastUsed: g.lastUsed, Callback: strings.Join(g.client.redirects, ", "), Devices: devices, ExpiresAt: expiry})
	}
	slices.SortFunc(out, func(a, b Authorization) int {
		if n := a.ExpiresAt.Compare(b.ExpiresAt); n != 0 {
			return -n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// RevokeAuthorization consumes the authenticated subject from
// the management route. A foreign ID is indistinguishable from an unknown ID.
func (b *Broker) RevokeAuthorization(subject, id string) error {
	if !identity(subject) || !challengePattern.MatchString(id) {
		return ErrAuthorizationNotFound
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cleanup()
	for g := range b.grants {
		if g.id == id && g.login.Subject == subject && g.access != ([32]byte{}) {
			return b.removeGrant(g)
		}
	}
	return ErrAuthorizationNotFound
}
