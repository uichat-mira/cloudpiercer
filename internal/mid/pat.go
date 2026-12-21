package mid

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrPATInvalid = errors.New("invalid personal access authorization")
var ErrPATUnavailable = errors.New("personal access authorization unavailable")

func validPATDays(n int) bool { return n == 0 || n == 7 || n == 30 || n == 90 || n == 365 }
func validPATName(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 80 && strings.IndexFunc(s, unicode.IsControl) < 0
}

type PATRequest struct {
	Name      string
	Days      int
	Devices   []string
	ReplaceID string
}
type PATResult struct {
	ID        string
	Token     string
	ExpiresAt time.Time
}

// IssuePAT takes the subject established by the management authentication
// boundary. The issuer owns its tokens and never calls an identity provider.
func (b *Broker) IssuePAT(subject string, request PATRequest) (PATResult, error) {
	if b.grantStore == nil || !identity(subject) {
		return PATResult{}, ErrPATInvalid
	}
	b.mu.Lock()
	b.cleanup()
	var old *grant
	if request.ReplaceID != "" {
		for g := range b.grants {
			if g.id == request.ReplaceID && g.patName != "" && g.login.Subject == subject {
				old = g
				break
			}
		}
		if old == nil {
			b.mu.Unlock()
			return PATResult{}, ErrAuthorizationNotFound
		}
		request.Name, request.Days = old.patName, old.patDays
		if !b.policy.AccountWide {
			request.Devices = nil
			for id := range old.pins {
				request.Devices = append(request.Devices, id)
			}
		}
	}
	b.mu.Unlock()
	if b.policy.AccountWide {
		if len(request.Devices) != 0 {
			return PATResult{}, ErrPATInvalid
		}
		request.Devices = b.policy.Devices(subject)
	}
	if !validPATName(request.Name) || !validPATDays(request.Days) || len(request.Devices) == 0 || len(request.Devices) > 256 {
		return PATResult{}, ErrPATInvalid
	}
	pins := b.policy.Snapshot(subject, request.Devices)
	if len(pins) != len(request.Devices) || (old != nil && !b.policy.AccountWide && !maps.Equal(old.pins, pins)) {
		return PATResult{}, ErrPATInvalid
	}
	return b.issuePAT(subject, request, pins, old)
}

func patContext(parent context.Context, expiry time.Time) (context.Context, context.CancelFunc) {
	if expiry.IsZero() {
		return context.WithCancel(parent)
	}
	return context.WithDeadline(parent, expiry)
}

func (b *Broker) issuePAT(subject string, request PATRequest, pins map[string][32]byte, old *grant) (PATResult, error) {
	if b.grantStore == nil || !validPATName(request.Name) || !validPATDays(request.Days) || len(pins) == 0 ||
		len(request.Devices) != len(pins) || !identity(subject) {
		return PATResult{}, ErrPATInvalid
	}
	if !maps.Equal(pins, b.policy.Snapshot(subject, request.Devices)) {
		return PATResult{}, ErrPATInvalid
	}
	h := b.policy.Restore(subject, pins)
	if h == nil {
		return PATResult{}, ErrPATInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cleanup()
	if old != nil {
		if !b.grants[old] || old.login.Subject != subject || old.patName == "" || (!b.policy.AccountWide && !maps.Equal(pins, old.pins)) {
			return PATResult{}, ErrAuthorizationNotFound
		}
	} else if len(b.grants) >= maxGrants {
		return PATResult{}, ErrPATUnavailable
	}
	var version string
	if b.app.local != nil {
		_, version = b.app.local.Active(subject)
		if version == "" {
			return PATResult{}, ErrPATInvalid
		}
	}
	token := patPrefix + randomValue()
	var expiry time.Time
	if request.Days != 0 {
		expiry = time.Now().Add(time.Duration(request.Days) * 24 * time.Hour)
	}
	gctx, cancel := patContext(context.Background(), expiry)
	g := &grant{id: randomValue(), patName: request.Name, patDays: request.Days, pins: maps.Clone(pins),
		login: Login{Subject: subject, LocalVersion: version}, handler: h, ctx: gctx, cancel: cancel,
		access: sha256.Sum256([]byte(token)), accessExpiry: expiry}
	if err := b.saveGrantChange(old, g); err != nil {
		cancel()
		return PATResult{}, ErrPATUnavailable
	}
	if old != nil {
		b.drop(old)
	}
	b.grants[g] = true
	b.access[g.access] = g
	return PATResult{ID: g.id, Token: token, ExpiresAt: expiry}, nil
}

// Called with the broker mutex. LastUsed is a sampled authorization timestamp,
// not an audit log. Persist at most once per five-minute window per grant.
func (b *Broker) touchGrant(g *grant) {
	now := time.Now()
	if now.Sub(g.lastUsed) < 5*time.Minute {
		return
	}
	next := *g
	next.lastUsed = now
	if b.saveGrantChange(g, &next) == nil {
		g.lastUsed = now
	}
}

func (b *Broker) PATEnabled() bool { return b.grantStore != nil }
