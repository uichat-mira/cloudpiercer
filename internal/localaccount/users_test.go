package localaccount

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/uichat-mira/cloudpiercer/internal/secretfile"
)

func TestAccounts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := secretfile.Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const pw = "fixture test password"
	if s.Create("Alice", pw, false) == nil || s.Create("Alice", pw, true) != nil || s.SetRegistration(true) != nil {
		t.Fatal("registration policy")
	}
	results := make(chan error, 2)
	for _, name := range []string{"Bob", "bob"} {
		go func() { results <- s.Create(name, pw, false) }()
	}
	if (<-results == nil) == (<-results == nil) {
		t.Fatal("duplicate username")
	}
	a, v, err := s.Authenticate("alice", pw)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Authenticate("Bob", pw)
	if err != nil || b.ID == a.ID {
		t.Fatal("shared identity")
	}
	if s.Password(a.ID, "wrong", pw, false) == nil || s.Password(a.ID, pw, pw+"2", false) != nil {
		t.Fatal("change")
	}
	if _, _, err = s.Authenticate("Alice", pw); err == nil {
		t.Fatal("old password")
	}
	if s.Password(a.ID, "", pw+"3", true) != nil || s.Disable(b.ID, true) != nil {
		t.Fatal("admin")
	}
	raw, _ := os.ReadFile(s.path)
	if bytes.Contains(raw, []byte(pw)) {
		t.Fatal("plaintext")
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, v2, err := s.Authenticate("Alice", pw+"3")
	if err != nil || u.ID != a.ID || v2 == v {
		t.Fatal("lost identity")
	}
	if _, _, err = s.Authenticate("bob", pw); err == nil {
		t.Fatal("disabled")
	}
	if _, open := s.List(); !open {
		t.Fatal("lost registration policy")
	}
	if err = secretfile.Write(s.path, []byte("null")); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(dir); err == nil {
		t.Fatal("corrupt storage accepted")
	}
}
