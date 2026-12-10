package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRegistry(t *testing.T) {
	dir := t.TempDir()
	token := strings.Repeat("1", 64)
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	a, b := strings.Repeat("2", 64), strings.Repeat("3", 64)
	good := fmt.Sprintf(`{"devices":[{"id":"a","pin":"%s"},{"id":"b","pin":"%s"}],"consumers":[{"token_file":"token","devices":["a","b"]}]}`, a, b)
	path := filepath.Join(dir, "registry.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(good)
	if r, legacy, err := loadRegistry(path, "", ""); err != nil || legacy || r == nil {
		t.Fatalf("valid registry: %v", err)
	}
	if r, legacy, err := loadRegistry("", a, filepath.Join(dir, "token")); err != nil || !legacy || r == nil {
		t.Fatalf("legacy: %v", err)
	}
	if _, _, err := loadRegistry(path, a, ""); err == nil {
		t.Fatal("mixed registry and pilot flags")
	}
	cases := []string{
		strings.Replace(good, b, a, 1),
		strings.Replace(good, `"id":"b"`, `"id":"a"`, 1),
		strings.Replace(good, `"id":"b"`, `"id":"bad/id"`, 1),
		strings.Replace(good, `"a","b"`, `"a","unknown"`, 1),
		strings.Replace(good, `"a","b"`, `"a","a"`, 1),
		strings.Replace(good, `"a","b"`, ``, 1),
		strings.Replace(good, `"token_file":"token"`, `"token_file":"missing"`, 1),
		strings.Replace(good, `"id":"b"`, `"id":"b","extra":1`, 1),
		strings.Replace(good, `"consumers":[`, `"consumers":[{"token_file":"token","devices":["a"]},`, 1),
		good + "{}",
		`{"devices":[],"consumers":[]}`,
	}
	for i, s := range cases {
		write(s)
		if _, _, err := loadRegistry(path, "", ""); err == nil {
			t.Errorf("invalid registry %d accepted", i)
		}
	}
}
