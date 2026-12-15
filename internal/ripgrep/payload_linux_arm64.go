//go:build !android

package ripgrep

import _ "embed"

//go:embed assets/linux-arm64.gz
var payload []byte
