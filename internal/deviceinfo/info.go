// Package deviceinfo describes a device for display. It never identifies a principal.
package deviceinfo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type Info struct {
	Hostname string `json:"hostname,omitempty"`
	OS       string `json:"os,omitempty"`
	Arch     string `json:"arch,omitempty"`
}

const ShortIDLength = 8

// FallbackName keeps legacy device labels consistent across Web and MCP.
func FallbackName(id string) string {
	return "设备 " + id[max(0, len(id)-ShortIDLength):]
}

func Local() Info {
	name, _ := os.Hostname()
	i := Info{Hostname: name, OS: runtime.GOOS, Arch: runtime.GOARCH}
	switch {
	case runtime.GOOS == "darwin":
		i.Hostname = systemName(name, "/usr/sbin/scutil", "--get", "ComputerName")
	case runtime.GOOS == "android" || (runtime.GOOS == "linux" && strings.HasPrefix(os.Getenv("PREFIX"), "/data/") && os.Getenv("ANDROID_ROOT") != ""):
		i.OS = "android"
		i.Hostname = systemName(name, "/system/bin/getprop", "ro.product.model")
	}
	return i
}

func systemName(fallback, path string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, path, args...).Output(); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name
		}
	}
	return fallback
}

// Older pairing servers reject unknown JSON fields. The optional header keeps
// their request body unchanged and carries non-ASCII names safely.
const Header = "Cloudpiercer-Device-Info"

func (i Info) Encode() string {
	data, _ := json.Marshal(i)
	return base64.RawURLEncoding.EncodeToString(data)
}

func Decode(s string) Info {
	var i Info
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(data, &i) != nil {
		return Info{}
	}
	return i
}
