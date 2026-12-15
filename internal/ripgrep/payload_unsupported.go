//go:build android || !((darwin || linux || windows) && (amd64 || arm64))

package ripgrep

// Android is not a desktop Linux release target; verify a compatible asset
// on Termux before declaring that platform supported.
var payload []byte
