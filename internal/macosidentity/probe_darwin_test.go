package macosidentity

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Build only a fixed, inert Go fixture in a fresh, isolated bundle.
// No CLI accepts a signing target. Never launch the resulting bundle.
func (s *security) probe(dir, version string, id ref) error {
	app := filepath.Join(dir, "Probe"+version+".app")
	if err := os.Mkdir(app, 0700); err != nil {
		return err
	}
	root := filepath.Join(app, "Contents")
	if err := os.MkdirAll(filepath.Join(root, "MacOS"), 0700); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>io.tomz.cloudpiercer.rel052.probe</string><key>CFBundleExecutable</key><string>probe</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleVersion</key><string>%s</string></dict></plist>`, version)
	if err := os.WriteFile(filepath.Join(root, "Info.plist"), []byte(plist), 0600); err != nil {
		return err
	}
	src := filepath.Join(dir, "probe"+version+".go")
	payload := fmt.Sprintf("package main\nfunc main(){println(%q)}\n", version)
	if err := os.WriteFile(src, []byte(payload), 0600); err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(root, "MacOS", "probe"), src)
	if out, e := cmd.CombinedOutput(); e != nil {
		return fmt.Errorf("build fixture: %w: %s", e, out)
	}
	var err error
	b := []byte(app)
	url := s.url(0, &b[0], int64(len(b)), true)
	defer s.release(url)
	var code, signer ref
	if err = status("read app", s.staticCode(url, 0, &code)); err != nil {
		return err
	}
	defer s.release(code)
	options := s.dict(0, &s.signerIdentity, &id, 1, 0, 0)
	defer s.release(options)
	if err = status("create signer", s.signer(options, 0, &signer)); err != nil {
		return err
	}
	defer s.release(signer)
	return status("sign", s.sign(signer, code, 0))
}

func TestIdentityChild(t *testing.T) {
	if os.Getenv("REL052_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	dir, op := os.Args[len(os.Args)-2], os.Args[len(os.Args)-1]
	s, err := loadSecurity()
	if err != nil {
		t.Fatal(err)
	}
	if op == "cleanup" || op == "lock" {
		var kc ref
		if err = status("open", s.open(filepath.Join(dir, "probe.keychain-db"), &kc)); err != nil {
			t.Fatal(err)
		}
		defer s.release(kc)
		if op == "lock" {
			if err = status("lock", s.lock(kc)); err != nil {
				t.Fatal(err)
			}
			return
		}
		if err = status("delete", s.remove(kc)); err != nil {
			t.Fatal(err)
		}
		return
	}
	pass := make([]byte, 32)
	defer clear(pass)
	if _, err = io.ReadFull(os.Stdin, pass); err != nil {
		t.Fatal(err)
	}
	id, err := s.acquire(dir, pass, op == "init")
	if err != nil {
		t.Fatal(err)
	}
	defer s.release(id)
	switch op {
	case "init":
	case "1", "2", "3", "4":
		if err = s.probe(dir, op, id); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("invalid operation")
	}
}

func TestMacIdentity(t *testing.T) {
	if os.Getenv("REL052_TEST") != "1" {
		t.Skip("opt-in isolated macOS keychains")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	original := exe
	exe = filepath.Join(t.TempDir(), "signer")
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(exe, data, 0700); err != nil {
		t.Fatal(err)
	}
	child := func(dir, op string, pass []byte) error {
		c := exec.Command(exe, "-test.run=^TestIdentityChild$", "--", dir, op)
		c.Env = append(os.Environ(), "REL052_CHILD=1")
		c.Stdin = bytes.NewReader(pass)
		if out, e := c.CombinedOutput(); e != nil {
			return fmt.Errorf("%w: %s", e, out)
		}
		return nil
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		out, e := exec.Command("/usr/bin/codesign", args...).CombinedOutput()
		if e != nil {
			t.Fatalf("%v: %s", e, out)
		}
		return string(out)
	}
	initStore := func() (string, []byte) {
		dir := t.TempDir()
		pass := make([]byte, 32)
		rand.Read(pass)
		t.Cleanup(func() {
			clear(pass)
			if _, e := os.Stat(filepath.Join(dir, "probe.keychain-db")); e == nil {
				if e = child(dir, "cleanup", nil); e != nil {
					t.Error(e)
				}
			}
		})
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- child(dir, "init", pass) }()
		}
		a, b := <-done, <-done
		check(a)
		check(b)
		return dir, pass
	}
	dir, pass := initStore()
	check(child(dir, "1", pass))
	check(child(dir, "lock", nil))
	if e := child(dir, "2", make([]byte, 32)); e == nil || !strings.Contains(e.Error(), "unlock: OSStatus") {
		t.Fatalf("locked: %v", e)
	}
	check(child(dir, "2", pass))
	a, b := filepath.Join(dir, "Probe1.app"), filepath.Join(dir, "Probe2.app")
	run("--verify", "--strict", a)
	_, req, ok := strings.Cut(run("-dr", "-", a), "designated => ")
	if !ok || !strings.Contains(req, "certificate leaf") {
		t.Fatal("no certificate requirement")
	}
	req = strings.TrimSpace(req)
	run("--verify", "--strict", "-R="+req, b)
	hash := func(p string) string {
		_, tail, ok := strings.Cut(run("-dvvv", p), "CDHash=")
		if !ok {
			t.Fatal("missing CDHash")
		}
		return strings.Fields(tail)[0]
	}
	if hash(a) == hash(b) {
		t.Fatal("same code hash")
	}
	t.Log("cross-process requirement matched", hash(a), hash(b))
	other, p := initStore()
	check(child(other, "2", p))
	neg := filepath.Join(other, "Probe2.app")
	run("--verify", "--strict", neg)
	if out, e := exec.Command("/usr/bin/codesign", "--verify", "-R="+req, neg).CombinedOutput(); e == nil || !bytes.Contains(out, []byte("requirement")) {
		t.Fatalf("expected requirement mismatch: %v %s", e, out)
	}
	check(child(other, "cleanup", nil))
	if e := child(other, "init", p); e == nil || !strings.Contains(e.Error(), "missing keychain") {
		t.Fatalf("missing keychain: %v", e)
	}
	if os.Getenv("REL052_REBUILD") == "1" {
		next := exe + ".next"
		if out, e := exec.Command("go", "test", "-c", "-ldflags=-s -w", "-o", next, ".").CombinedOutput(); e != nil {
			t.Fatalf("build second signer: %v: %s", e, out)
		}
		if hash(original) == hash(next) {
			t.Fatal("expected different signer build")
		}
		if err := os.Rename(next, exe); err != nil {
			t.Fatal(err)
		}
		fresh, secret := initStore()
		if e := child(fresh, "3", secret); e != nil {
			t.Fatalf("fresh identity: %v", e)
		}
		run("--verify", "--strict", filepath.Join(fresh, "Probe3.app"))
		t.Log("rebuilt signer works with fresh identity")
		e := child(dir, "3", pass)
		if err := os.WriteFile(next, data, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, exe); err != nil {
			t.Fatal(err)
		}
		if err := child(dir, "4", pass); err != nil {
			t.Fatalf("restored signer: %v", err)
		}
		run("--verify", "--strict", "-R="+req, filepath.Join(dir, "Probe4.app"))
		t.Log("restored signer works with original identity")
		if e != nil {
			t.Errorf("rebuilt signer with original identity: %v", e)
			return
		}
		run("--verify", "--strict", "-R="+req, filepath.Join(dir, "Probe3.app"))
	}
	check(os.Remove(filepath.Join(dir, "identity.der")))
	if e := child(dir, "init", pass); e == nil || !strings.Contains(e.Error(), "missing identity pin") {
		t.Fatalf("missing pin: %v", e)
	}
}
