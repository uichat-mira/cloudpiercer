//go:build (android && !arm64) || !((darwin || linux || windows) && (amd64 || arm64))

package ripgrep

var payload []byte
