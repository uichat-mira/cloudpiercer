package pairing

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
	"golang.org/x/time/rate"
)

const (
	lifetime     = 3 * time.Minute
	pollInterval = 2 * time.Second
	maxPending   = 32
	alphabet     = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

var (
	ErrUnavailable = errors.New("pairing request unavailable")
	ErrPending     = errors.New("pairing approval pending")
	ErrSlowDown    = errors.New("pairing rate limit")
	validSlot      = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
)

// Request is the immutable association shown to the approver. Its fingerprint
// must be derived from the validated device request by the transport adapter.
type Request struct {
	DeviceID    string
	Fingerprint [32]byte
}

type Ticket struct {
	UserCode   string
	PollSecret string
	ExpiresAt  time.Time
}

// Approval is an association decision only, not a device credential or a grant.
type Approval struct {
	Name string
	Info deviceinfo.Info
	Request
	Subject   string
	Reference string
}

type pending struct {
	name      string
	info      deviceinfo.Info
	request   Request
	code      string
	expires   time.Time
	nextPoll  time.Time
	subject   string
	reference string
}

// Queue owns only short-lived pairing requests for one server instance.
// authorize must check a separately authenticated management subject against
// explicit device-slot policy. It must not perform network I/O or reenter Queue.
type Queue struct {
	mu        sync.Mutex
	byCode    map[string][32]byte
	bySecret  map[[32]byte]*pending
	authorize func(subject, deviceID string) bool
	now       func() time.Time
	starts    *rate.Limiter
	reviews   *rate.Limiter
}

func New(authorize func(subject, deviceID string) bool) (*Queue, error) {
	if authorize == nil {
		return nil, errors.New("pairing management policy required")
	}
	return &Queue{
		byCode:    make(map[string][32]byte),
		bySecret:  make(map[[32]byte]*pending),
		authorize: authorize,
		now:       time.Now,
		starts:    rate.NewLimiter(rate.Every(10*time.Second), 5),
		reviews:   rate.NewLimiter(rate.Every(time.Second), 10),
	}, nil
}

func userCode() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	var code [9]byte
	for i, v := range b {
		j := i
		if i >= 4 {
			j++
		}
		code[j] = alphabet[int(v)&31]
	}
	code[4] = '-'
	return string(code[:]), nil
}

func (q *Queue) remove(hash [32]byte, p *pending) {
	delete(q.byCode, p.code)
	delete(q.bySecret, hash)
}

func (q *Queue) prune(now time.Time) {
	for hash, p := range q.bySecret {
		if !now.Before(p.expires) {
			q.remove(hash, p)
		}
	}
}

func (q *Queue) Begin(req Request) (Ticket, error) { return q.BeginWithInfo(req, deviceinfo.Info{}) }
func (q *Queue) BeginWithInfo(req Request, info deviceinfo.Info) (Ticket, error) {
	if !validSlot.MatchString(req.DeviceID) || req.Fingerprint == ([32]byte{}) {
		return Ticket{}, ErrUnavailable
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	q.prune(now)
	if !q.starts.AllowN(now, 1) || len(q.bySecret) >= maxPending {
		return Ticket{}, ErrSlowDown
	}
	for range 8 {
		code, err := userCode()
		if err != nil {
			return Ticket{}, err
		}
		if _, exists := q.byCode[code]; exists {
			continue
		}
		secret := rand.Text()
		hash := sha256.Sum256([]byte(secret))
		if _, exists := q.bySecret[hash]; exists {
			continue
		}
		p := &pending{info: info, request: req, code: code, expires: now.Add(lifetime), nextPoll: now.Add(pollInterval)}
		q.byCode[code] = hash
		q.bySecret[hash] = p
		return Ticket{UserCode: code, PollSecret: secret, ExpiresAt: p.expires}, nil
	}
	return Ticket{}, ErrUnavailable
}

func (q *Queue) review(subject, code string, now time.Time) (*pending, error) {
	q.prune(now)
	if !q.reviews.AllowN(now, 1) {
		return nil, ErrSlowDown
	}
	hash, ok := q.byCode[code]
	p := q.bySecret[hash]
	if !ok || p == nil || p.subject != "" || subject == "" || !q.authorize(subject, p.request.DeviceID) {
		return nil, ErrUnavailable
	}
	return p, nil
}

func (q *Queue) Review(subject, code string) (Request, error) {
	req, _, err := q.ReviewWithInfo(subject, code)
	return req, err
}
func (q *Queue) ReviewWithInfo(subject, code string) (Request, deviceinfo.Info, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.review(subject, code, q.now())
	if err != nil {
		return Request{}, deviceinfo.Info{}, err
	}
	return p.request, p.info, nil
}

// Approve requires the exact reviewed request. Reference is an opaque
// management-session identifier, never a bearer token.
func (q *Queue) Approve(subject, code string, reviewed Request, reference string) error {
	return q.ApproveNamed(subject, code, reviewed, reference, "")
}

// ApproveNamed records only the owner-provided override, never a device-supplied alias.
func (q *Queue) ApproveNamed(subject, code string, reviewed Request, reference, name string) error {
	if len(reference) > 128 {
		return ErrUnavailable
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	p, err := q.review(subject, code, q.now())
	if err != nil {
		return err
	}
	if p.request != reviewed {
		return ErrUnavailable
	}
	if name != strings.TrimSpace(p.info.Hostname) {
		p.name = name
	}
	p.subject = subject
	p.reference = reference
	return nil
}

// Claim verifies the immutable request and consumes the association once.
// Credential issuance and durable binding remain the adapter's responsibility.
func (q *Queue) Claim(secret string, request Request) (Approval, error) {
	if len(secret) < 26 || len(secret) > 128 {
		return Approval{}, ErrUnavailable
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	q.prune(now)
	hash := sha256.Sum256([]byte(secret))
	p := q.bySecret[hash]
	if p == nil || p.request != request {
		return Approval{}, ErrUnavailable
	}
	if now.Before(p.nextPoll) {
		return Approval{}, ErrSlowDown
	}
	p.nextPoll = now.Add(pollInterval)
	if p.subject == "" {
		return Approval{}, ErrPending
	}
	if !q.authorize(p.subject, p.request.DeviceID) {
		q.remove(hash, p)
		return Approval{}, ErrUnavailable
	}
	q.remove(hash, p)
	return Approval{Name: p.name, Info: p.info, Request: p.request, Subject: p.subject, Reference: p.reference}, nil
}
