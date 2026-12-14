package mid

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrPATInvalid = errors.New("invalid personal access authorization")
var ErrPATUnavailable = errors.New("personal access authorization unavailable")

func validPATDays(n int) bool { return n == 7 || n == 30 || n == 90 || n == 365 }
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

// BeginPAT requires a fresh independently consented MID offline family for
// each static credential. No management bearer or existing OAuth family is reused.
func (b *Broker) BeginPAT(w http.ResponseWriter, r *http.Request, subject string, request PATRequest, complete func(http.ResponseWriter, *http.Request, PATResult, error), authorize func(*http.Request) bool) error {
	if b.grantStore == nil || !identity(subject) || complete == nil || authorize == nil {
		return ErrPATInvalid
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
			return ErrAuthorizationNotFound
		}
		request.Name, request.Days = old.patName, old.patDays
		request.Devices = nil
		for id := range old.pins {
			request.Devices = append(request.Devices, id)
		}
	}
	b.mu.Unlock()
	if !validPATName(request.Name) || !validPATDays(request.Days) || len(request.Devices) == 0 || len(request.Devices) > 256 {
		return ErrPATInvalid
	}
	pins := b.policy.Snapshot(subject, request.Devices)
	if len(pins) != len(request.Devices) {
		return ErrPATInvalid
	}
	if old != nil && !maps.Equal(old.pins, pins) {
		return ErrPATInvalid
	}
	b.app.beginOAuth(w, r, true, true, func(w http.ResponseWriter, r *http.Request, l Login) {
		if l.Subject != subject || !authorize(r) {
			complete(w, r, PATResult{}, ErrPATInvalid)
			return
		}
		result, err := b.issuePAT(r.Context(), l, request, pins, old)
		complete(w, r, result, err)
	})
	return nil
}

func (b *Broker) issuePAT(ctx context.Context, l Login, request PATRequest, pins map[string][32]byte, old *grant) (PATResult, error) {
	if b.grantStore == nil || !validPATName(request.Name) || !validPATDays(request.Days) || len(pins) == 0 ||
		len(request.Devices) != len(pins) || !validLongLogin(l) || l.serviceRevision < 1 {
		return PATResult{}, ErrPATInvalid
	}
	if err := b.app.validateDelegatedLogin(ctx, l); err != nil {
		if errors.Is(err, errGrantInvalid) {
			return PATResult{}, ErrPATInvalid
		}
		return PATResult{}, ErrPATUnavailable
	}
	if !maps.Equal(pins, b.policy.Snapshot(l.Subject, request.Devices)) {
		return PATResult{}, ErrPATInvalid
	}
	h := b.policy.Restore(l.Subject, pins)
	if h == nil {
		return PATResult{}, ErrPATInvalid
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cleanup()
	if old != nil {
		if !b.grants[old] || old.login.Subject != l.Subject || old.patName == "" || !maps.Equal(pins, old.pins) {
			return PATResult{}, ErrAuthorizationNotFound
		}
	} else if len(b.grants) >= maxGrants {
		return PATResult{}, ErrPATUnavailable
	}
	token := patPrefix + randomValue()
	expiry := minTime(time.Now().Add(time.Duration(request.Days)*24*time.Hour), l.absoluteDeadline())
	gctx, cancel := context.WithDeadline(context.Background(), expiry)
	g := &grant{id: randomValue(), patName: request.Name, patDays: request.Days, pins: maps.Clone(pins), login: l, handler: h, ctx: gctx, cancel: cancel, access: sha256.Sum256([]byte(token)), accessExpiry: expiry}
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
