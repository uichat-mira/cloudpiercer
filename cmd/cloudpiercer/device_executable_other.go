//go:build !linux

package main

import "os"

func deviceExecutable() (string, error) { return os.Executable() }
