//go:build windows || darwin || (linux && !android)

package localprocess

// ProcessInfo is the native list_processes observation, not an owned
// session or a capability to operate on that process.
type ProcessInfo struct {
	PID                  int
	Command, CPU, Memory string
}
