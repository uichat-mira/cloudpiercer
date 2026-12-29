//go:build !windows

package main

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// runsvdir discovers new services asynchronously. Only retry an actual sv
// status exit. A failed exec (such as EACCES) cannot be fixed by waiting.
func waitTermuxSupervisor(ctx context.Context, sv, dir string) error {
	ready, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		_, err := nativeOutput(ready, sv, "status", dir)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return nil
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return err
		}
		select {
		case <-ready.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("Termux runit supervisor not ready; open a new Termux shell or use cloudpiercer foreground")
		case <-time.After(250 * time.Millisecond):
		}
	}
}
