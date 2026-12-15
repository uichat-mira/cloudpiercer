package main

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDeviceCheckRejectsInvalidConfiguration(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"-dc-config", "relative.json"},
		{"-dc-config", filepath.Join(t.TempDir(), "missing.json")},
		{"-dc-config", filepath.Join(t.TempDir(), "missing.json"), "-paired-dir", "relative"},
	} {
		if err := deviceCheck(context.Background(), args); err == nil {
			t.Fatalf("accepted invalid device-check arguments: %v", args)
		}
	}
}
