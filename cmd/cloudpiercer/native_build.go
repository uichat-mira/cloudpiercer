//go:build cloudpiercer_native

package main

// Keep the packaged provider visible in go version -m, including trimpath builds.
func init() { deviceProvider = "native" }
