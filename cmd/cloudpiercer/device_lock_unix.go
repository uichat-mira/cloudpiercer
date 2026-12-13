//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func lockPairedDevice(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "device.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errDeviceLockBusy
		}
		return nil, fmt.Errorf("device lock unavailable: %w", err)
	}
	return f, nil
}
