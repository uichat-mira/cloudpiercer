//go:build !android

package ripgrep

import _ "embed"

//go:embed assets/linux-amd64.gz
var payload []byte
