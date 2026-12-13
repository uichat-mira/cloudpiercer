//go:build !darwin && !linux && !windows

package main

import (
	"context"
	"errors"
)

func nativeService(context.Context, string, serviceSpec) error {
	return errors.New("native device service unsupported on this platform")
}
