package main

import (
	"os"
	"testing"
)

func TestMappedProgramMatchesRunningFile(t *testing.T) {
	path, err := mappedProgram()
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(exe)
	if err != nil || !os.SameFile(a, b) {
		t.Fatalf("program %s; executable %s: %v", path, exe, err)
	}
}
