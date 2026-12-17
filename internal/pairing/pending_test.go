package pairing

import (
	"crypto/sha256"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
)

func TestAssociation(t *testing.T) {
	allowed := true
	q, err := New(func(subject, id string) bool { return allowed && subject == "owner" && id == "win" })
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	q.now = func() time.Time { return now }
	req := Request{"win", sha256.Sum256([]byte("fixture"))}
	info := deviceinfo.Info{Hostname: "电脑", OS: "windows", Arch: "amd64"}
	ticket, err := q.BeginWithInfo(req, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(ticket.UserCode) != 9 || ticket.ExpiresAt != now.Add(lifetime) {
		t.Fatal("invalid ticket")
	}
	if _, err := q.Claim(ticket.UserCode, req); !errors.Is(err, ErrUnavailable) {
		t.Fatal("short code used as secret")
	}
	if _, err := q.Review("consumer", ticket.UserCode); !errors.Is(err, ErrUnavailable) {
		t.Fatal("consumer reviewed request")
	}
	got, shown, err := q.ReviewWithInfo("owner", ticket.UserCode)
	if err != nil || got != req || shown != info {
		t.Fatal("review mismatch", err)
	}
	if _, err := q.Claim(ticket.PollSecret, req); !errors.Is(err, ErrSlowDown) {
		t.Fatal("poll limit")
	}
	now = now.Add(pollInterval)
	if _, err := q.Claim(ticket.PollSecret, req); !errors.Is(err, ErrPending) {
		t.Fatal("unapproved claim")
	}
	wrong := req
	wrong.Fingerprint[0] ^= 1
	if err := q.Approve("owner", ticket.UserCode, wrong, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal("changed request approved")
	}
	if err := q.Approve("consumer", ticket.UserCode, req, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal("unauthorized approval")
	}
	if err := q.Approve("owner", ticket.UserCode, req, ""); err != nil {
		t.Fatal(err)
	}
	if err := q.Approve("owner", ticket.UserCode, req, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatal("repeat approval")
	}
	now = now.Add(pollInterval)
	other, _ := New(func(string, string) bool { return true })
	if _, err := other.Claim(ticket.PollSecret, req); !errors.Is(err, ErrUnavailable) {
		t.Fatal("cross-instance claim")
	}
	var claims atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			a, err := q.Claim(ticket.PollSecret, req)
			if err == nil {
				if a.Request != req || a.Subject != "owner" || a.Info != info {
					t.Error("wrong approval")
				}
				claims.Add(1)
			} else if !errors.Is(err, ErrUnavailable) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatalf("claims: %d", claims.Load())
	}
}

func TestExpiryAndRevokedApproval(t *testing.T) {
	allowed := true
	q, _ := New(func(string, string) bool { return allowed })
	now := time.Now()
	q.now = func() time.Time { return now }
	req := Request{"win", sha256.Sum256([]byte("fixture"))}
	for _, expire := range []bool{true, false} {
		ticket, err := q.Begin(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Approve("owner", ticket.UserCode, req, ""); err != nil {
			t.Fatal(err)
		}
		if expire {
			now = ticket.ExpiresAt
		} else {
			now = now.Add(pollInterval)
			allowed = false
		}
		if _, err := q.Claim(ticket.PollSecret, req); !errors.Is(err, ErrUnavailable) {
			t.Fatal("expired or revoked approval claimed", err)
		}
		allowed = true
	}
}

func TestBounds(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("missing policy accepted")
	}
	q, _ := New(func(string, string) bool { return false })
	now := time.Now()
	q.now = func() time.Time { return now }
	req := Request{"win", sha256.Sum256([]byte("fixture"))}
	for range 5 {
		if _, err := q.Begin(req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.Begin(req); !errors.Is(err, ErrSlowDown) {
		t.Fatal("start limit")
	}
	for range 10 {
		if _, err := q.Review("owner", "unknown"); !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
	}
	if _, err := q.Review("owner", "unknown"); !errors.Is(err, ErrSlowDown) {
		t.Fatal("review limit")
	}
	now = now.Add(lifetime)
	if _, err := q.Begin(req); err != nil {
		t.Fatal(err)
	}
	if len(q.bySecret) != 1 || len(q.byCode) != 1 {
		t.Fatal("expired requests retained")
	}
}
