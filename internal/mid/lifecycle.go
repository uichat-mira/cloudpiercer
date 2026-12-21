package mid

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	errGrantInvalid   = errors.New("delegated authorization is no longer valid")
	errMIDUnavailable = errors.New("MID authorization temporarily unavailable")
	errMIDNotSent     = errors.New("MID request not sent")
	midRefreshPattern = regexp.MustCompile(`^mar_v1\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}$`)
)

type midHTTPError struct {
	status int
	code   string
}

func (e *midHTTPError) Error() string { return "MID request failed" }

type applicationToken struct {
	appIdentity
	AccessToken              string    `json:"access_token"`
	TokenType                string    `json:"token_type"`
	ExpiresIn                int       `json:"expires_in"`
	Scope                    string    `json:"scope,omitempty"`
	RefreshToken             string    `json:"refresh_token,omitempty"`
	RefreshExpiresAt         time.Time `json:"refreshExpiresAt,omitempty"`
	RefreshAbsoluteExpiresAt time.Time `json:"refreshAbsoluteExpiresAt,omitempty"`
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func (l Login) absoluteDeadline() time.Time {
	if l.refresh != "" {
		return l.refreshAbsoluteExpiresAt
	}
	return l.ExpiresAt
}
func (l Login) deadline() time.Time {
	if l.refresh != "" {
		return minTime(l.refreshExpiresAt, l.refreshAbsoluteExpiresAt)
	}
	return l.ExpiresAt
}
func (g *grant) deadline() time.Time {
	if g.patName != "" {
		return g.accessExpiry
	}
	d := g.login.deadline()
	if !g.refreshExpiry.IsZero() {
		d = minTime(d, g.refreshExpiry)
	}
	return d
}

// Only a PAT may explicitly have no time-based expiry.
func (g *grant) live(now time.Time) bool {
	return (g.patName != "" && g.patDays == 0 && g.accessExpiry.IsZero()) || g.deadline().After(now)
}

func validLongLogin(l Login) bool {
	now := time.Now()
	return midRefreshPattern.MatchString(l.refresh) &&
		l.refreshExpiresAt.After(now) && !l.refreshExpiresAt.After(now.Add(90*24*time.Hour+time.Minute)) &&
		!l.refreshAbsoluteExpiresAt.After(now.Add(365*24*time.Hour+time.Minute)) &&
		!l.refreshExpiresAt.After(l.refreshAbsoluteExpiresAt) && !l.ExpiresAt.After(l.refreshExpiresAt)
}

func (a *Application) tokenLogin(t applicationToken, offline bool) (Login, error) {
	l := Login{Subject: t.Subject, ExpiresAt: t.ExpiresAt, token: t.AccessToken, refresh: t.RefreshToken,
		refreshExpiresAt: t.RefreshExpiresAt, refreshAbsoluteExpiresAt: t.RefreshAbsoluteExpiresAt}
	if !a.validIdentity(t.appIdentity) || t.TokenType != "Bearer" ||
		t.ExpiresIn < 1 || t.ExpiresIn > 3600 || !appTokenPattern.MatchString(t.AccessToken) ||
		!a.allowed(t.Subject) {
		return Login{}, errGrantInvalid
	}
	if offline {
		if t.Scope != "offline_access" || !validLongLogin(l) {
			return Login{}, errGrantInvalid
		}
	} else if t.Scope != "" || t.RefreshToken != "" || !t.RefreshExpiresAt.IsZero() || !t.RefreshAbsoluteExpiresAt.IsZero() {
		return Login{}, errGrantInvalid
	}
	return l, nil
}

func classifyRead(err error) error {
	var status *midHTTPError
	if errors.As(err, &status) && status.status == http.StatusUnauthorized && (status.code == "OAUTH_REAUTH_REQUIRED" || status.code == "AUTH_REAUTH_REQUIRED") {
		return errGrantInvalid
	}
	return errMIDUnavailable
}

func (a *Application) validateLogin(ctx context.Context, l Login) error {
	if !l.ExpiresAt.After(time.Now()) || !appTokenPattern.MatchString(l.token) || !a.allowed(l.Subject) {
		return errGrantInvalid
	}
	var verified appIdentity
	if err := a.exchange(ctx, "GET", "/v1/oauth/application-session", "", l.token, &verified); err != nil {
		return classifyRead(err)
	}
	if !a.validIdentity(verified) || verified.Subject != l.Subject || !verified.ExpiresAt.Equal(l.ExpiresAt) {
		return errGrantInvalid
	}
	return nil
}

// ManagementProfile reads display data only after the application identity was
// validated. The caller retains no MID access credential in its local session.
func (a *Application) ManagementProfile(ctx context.Context, l Login) (string, error) {
	if a.local != nil {
		u, v := a.local.Active(l.Subject)
		if v == "" || v != l.LocalVersion || !l.ExpiresAt.After(time.Now()) {
			return "", errGrantInvalid
		}
		return u.Name, nil
	}
	var profile struct {
		Subject  string `json:"subject"`
		Username string `json:"preferred_username"`
		Name     string `json:"name,omitempty"`
		Picture  string `json:"picture,omitempty"`
	}
	if err := a.exchange(ctx, "GET", "/v1/oauth/application-session/profile", "", l.token, &profile); err != nil {
		return "", classifyRead(err)
	}
	if profile.Subject != l.Subject || strings.TrimSpace(profile.Username) == "" {
		return "", errGrantInvalid
	}
	return profile.Username, nil
}

// Only the canonical MID service binding is accepted. Pin the grant revision
// so an intervening service revoke and regrant cannot resurrect this consent.
func (a *Application) serviceRevision(ctx context.Context, l Login) (int64, error) {
	var catalog struct {
		Services []json.RawMessage `json:"services"`
	}
	if err := a.exchange(ctx, "GET", "/v1/oauth/application-session/services", "", l.token, &catalog); err != nil {
		return 0, classifyRead(err)
	}
	if catalog.Services == nil {
		return 0, errMIDUnavailable
	}
	var revision int64
	for _, raw := range catalog.Services {
		var item struct {
			AppID            string   `json:"appId"`
			ServiceID        string   `json:"serviceId"`
			Resource         string   `json:"resource"`
			Scopes           []string `json:"scopes"`
			Revision         int64    `json:"revision"`
			ManifestRevision int64    `json:"manifestRevision"`
		}
		if json.Unmarshal(raw, &item) != nil {
			return 0, errMIDUnavailable
		}
		if item.AppID == a.appID && item.ServiceID == ServiceID && item.Resource == a.origin+"/mcp" &&
			slices.Contains(item.Scopes, Scope) && item.ManifestRevision == a.revision && item.Revision > 0 {
			if revision != 0 {
				return 0, errMIDUnavailable
			}
			revision = item.Revision
		}
	}
	if revision == 0 {
		return 0, errGrantInvalid
	}
	return revision, nil
}

func (a *Application) validateDelegatedLogin(ctx context.Context, l Login) error {
	if a.local != nil {
		if !a.Current(l.Subject, l.LocalVersion) || !l.ExpiresAt.After(time.Now()) {
			return errGrantInvalid
		}
		return nil
	}
	if err := a.validateLogin(ctx, l); err != nil {
		return err
	}
	rev, err := a.serviceRevision(ctx, l)
	if err != nil {
		return err
	}
	// Legacy short grants have no pinned revision and cannot be upgraded.
	// Revision 1 proves that no service revocation/regrant occurred; a
	// changed revision requires a fresh explicit consent.
	if (l.serviceRevision == 0 && rev != 1) ||
		(l.serviceRevision > 0 && rev != l.serviceRevision) {
		return errGrantInvalid
	}
	return nil
}

func (a *Application) refreshLogin(ctx context.Context, l Login) (Login, error) {
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {a.clientID()}, "refresh_token": {l.refresh}}
	var t applicationToken
	if err := a.exchange(ctx, "POST", "/v1/oauth/token", form.Encode(), "", &t); err != nil {
		return Login{}, err
	}
	next, err := a.tokenLogin(t, true)
	if err != nil || next.Subject != l.Subject || next.refresh == l.refresh ||
		!next.refreshAbsoluteExpiresAt.Equal(l.refreshAbsoluteExpiresAt) {
		// A 200 response may already have consumed the old token.
		return Login{}, errMIDUnavailable
	}
	next.serviceRevision = l.serviceRevision
	return next, nil
}

// Validate identity and resource authorization on every request. Normal
// concurrent reads are independent; only a credential rotation is serialized.
func (b *Broker) ensureGrant(ctx context.Context, g *grant) error {
	for {
		l, err := b.currentLogin(ctx, g)
		if err != nil {
			return err
		}
		err = b.app.validateDelegatedLogin(ctx, l)
		if !errors.Is(err, errGrantInvalid) {
			return err
		}
		b.mu.Lock()
		if !b.grants[g] {
			b.mu.Unlock()
			return errGrantInvalid
		}
		// Another request may have rotated a now-expired credential while
		// this read was in flight. Revalidate the replacement, not the tool.
		if g.login.token != l.token || g.refreshPending {
			b.mu.Unlock()
			continue
		}
		err = b.removeGrant(g)
		b.mu.Unlock()
		if err != nil {
			return errMIDUnavailable
		}
		return errGrantInvalid
	}
}

// Persist an intent before sending an upstream rotation request. A crash or
// ambiguous response cannot cause blind reuse of a spent MID credential.
func (b *Broker) currentLogin(ctx context.Context, g *grant) (Login, error) {
	if g == nil {
		return Login{}, errGrantInvalid
	}
	b.mu.Lock()
	if !b.grants[g] || g.ctx.Err() != nil || !g.deadline().After(time.Now()) {
		b.mu.Unlock()
		return Login{}, errGrantInvalid
	}
	l := g.login
	if !g.refreshPending && (l.refresh == "" || time.Until(l.ExpiresAt) > 30*time.Second) {
		b.mu.Unlock()
		return l, nil
	}
	if g.upstreamMu == nil {
		g.upstreamMu = &sync.Mutex{}
	}
	mu := g.upstreamMu
	b.mu.Unlock()
	mu.Lock()
	defer mu.Unlock()

	b.mu.Lock()
	if !b.grants[g] || g.ctx.Err() != nil || !g.deadline().After(time.Now()) {
		b.mu.Unlock()
		return Login{}, errGrantInvalid
	}
	l = g.login
	if g.refreshPending {
		b.mu.Unlock()
		// Explicit user reauthorization is required after an ambiguous
		// upstream rotation. Never replay the old MID refresh credential.
		return Login{}, errGrantInvalid
	}
	if l.refresh == "" || time.Until(l.ExpiresAt) > 30*time.Second {
		b.mu.Unlock()
		return l, nil
	}
	if ctx.Err() != nil {
		b.mu.Unlock()
		return Login{}, errMIDUnavailable
	}
	replacement := *g
	replacement.refreshPending = true
	if err := b.saveGrantChange(g, &replacement); err != nil {
		b.mu.Unlock()
		return Login{}, errMIDUnavailable
	}
	g.refreshPending = true
	b.mu.Unlock()

	// Once the intent is durable, finish the bounded exchange even when
	// the downstream request is cancelled. Never retry a tool call.
	next, err := b.app.refreshLogin(context.WithoutCancel(ctx), l)
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.grants[g] || g.ctx.Err() != nil {
		return Login{}, errGrantInvalid
	}
	if err != nil {
		var status *midHTTPError
		if errors.As(err, &status) && status.status == 400 && status.code == "OAUTH_INVALID_GRANT" {
			if b.removeGrant(g) != nil {
				return Login{}, errMIDUnavailable
			}
			return Login{}, errGrantInvalid
		}
		if errors.Is(err, errMIDNotSent) || (errors.As(err, &status) && status.status == 500 && status.code == "OAUTH_INTERNAL_ERROR") {
			// A request proven unsent or MID's explicit transaction failure is safe to retry.
			replacement = *g
			replacement.refreshPending = false
			if b.saveGrantChange(g, &replacement) == nil {
				g.refreshPending = false
			}
		}
		return Login{}, errMIDUnavailable
	}
	replacement = *g
	replacement.login = next
	replacement.refreshPending = false
	if b.saveGrantChange(g, &replacement) != nil {
		return Login{}, errMIDUnavailable
	}
	g.login, g.refreshPending = next, false
	return next, nil
}
