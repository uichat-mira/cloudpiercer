//go:build linux || darwin || windows

package localprovider

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestByteModeThroughSDK(t *testing.T) {
	cs, root := open(t, "read_file", "write_file")
	for _, data := range []string{"\x00\xff\r\n", "", strings.Repeat("\xff", 1<<20)} {
		encoded := base64.StdEncoding.EncodeToString([]byte(data))
		call(t, cs, "write_file", args{"path": "sample", "encoding": "base64", "content": encoded}, false)
		got := call(t, cs, "read_file", args{"path": "sample", "encoding": "base64"}, false)
		var result struct {
			Encoding, Data string
			Size           int
		}
		if err := json.Unmarshal([]byte(got), &result); err != nil || result.Encoding != "base64" || result.Data != encoded || result.Size != len(data) {
			t.Fatalf("byte round trip: size=%d, err=%v", result.Size, err)
		}
		if contents(t, filepath.Join(root, "sample")) != data {
			t.Fatal("file bytes differ")
		}
	}
	before := contents(t, filepath.Join(root, "sample"))
	for _, a := range []args{
		{"path": "sample", "encoding": "base64", "content": "AB=="},
		{"path": "sample", "encoding": "base64", "content": "AA==\r\n"},
		{"path": "sample", "encoding": "base64", "content": base64.StdEncoding.EncodeToString(make([]byte, (1<<20)+1))},
		{"path": "sample", "encoding": "base64", "content": "AA==", "mode": "append"},
		{"path": "sample", "encoding": "", "content": "AA=="},
		{"path": "sample", "encoding": nil, "content": "AA=="},
		{"path": filepath.Join(filepath.Dir(root), "protected", "marker"), "encoding": "base64", "content": "AA=="},
	} {
		call(t, cs, "write_file", a, true)
	}
	if contents(t, filepath.Join(root, "sample")) != before {
		t.Fatal("rejected byte mode changed original")
	}
	seed(t, root, "over", strings.Repeat("x", (1<<20)+1))
	for _, a := range []args{
		{"path": "over", "encoding": "base64"},
		{"path": "sample", "encoding": "base64", "length": 1},
		{"path": "sample", "encoding": "base64", "offset": 1},
		{"path": "sample", "encoding": ""},
		{"path": "sample", "encoding": "base64", "isUrl": true},
		{"path": filepath.Join(filepath.Dir(root), "protected", "marker"), "encoding": "base64"},
	} {
		call(t, cs, "read_file", a, true)
	}
	call(t, cs, "write_file", args{"path": "literal", "content": "AP8NCg=="}, false)
	if contents(t, filepath.Join(root, "literal")) != "AP8NCg==" {
		t.Fatal("default text unexpectedly decoded")
	}
}
