//go:build !linux && !darwin && !windows

package main

import (
	"errors"
	"os"
)

func lockPairedDevice(string) (*os.File, error) {
	return nil, errors.New("paired device locking unsupported on this platform")
}
