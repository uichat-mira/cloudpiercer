// Package devicerelease resolves a single pinned GitHub release for web and CLI.
package devicerelease

import (
	"encoding/json"
	"fmt"
	"regexp"
)

type Catalog struct {
	Tag           string    `json:"tag"`
	Revision      string    `json:"revision"`
	MinimumServer string    `json:"minimumServer"`
	Archives      []Archive `json:"archives"`
}

type Archive struct {
	Channel  string `json:"channel"`
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
}

type Download struct {
	Archive
	URL, Mirror string
}

const releaseBase = "https://github.com/uichat-mira/cloudpiercer/releases/download/"

var version = regexp.MustCompile(`^device-v(0|[1-9][0-9]*)(\.(0|[1-9][0-9]*)){2}(-rc\.[1-9][0-9]*)?$`)
var revision = regexp.MustCompile("^[0-9a-f]{40}$")
var digest = regexp.MustCompile("^[0-9a-f]{64}$")
var mirrorBase = regexp.MustCompile(`^https://[a-zA-Z0-9.-]+(/[a-zA-Z0-9_-]+)*$`)

func Parse(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	if !version.MatchString(c.Tag) || !revision.MatchString(c.Revision) || !revision.MatchString(c.MinimumServer) {
		return nil, fmt.Errorf("invalid device version or revision")
	}
	seen := map[string]bool{}
	for _, a := range c.Archives {
		switch a.Platform + "-" + a.Arch {
		case "darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64", "windows-amd64", "android-arm64":
		default:
			return nil, fmt.Errorf("unsupported device platform")
		}
		name := fmt.Sprintf("cloudpiercer-%s-%s-%s-%s.zip", c.Tag, a.Channel, a.Platform, a.Arch)
		if (a.Channel != "classic" && a.Channel != "native") || a.Name != name || seen[name] || a.Bytes <= 0 || a.Bytes > 128<<20 || !digest.MatchString(a.SHA256) {
			return nil, fmt.Errorf("invalid or duplicate archive %q", a.Name)
		}
		seen[name] = true
	}
	for _, channel := range []string{"classic", "native"} {
		for _, target := range []string{"darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64", "windows-amd64"} {
			if !seen[fmt.Sprintf("cloudpiercer-%s-%s-%s.zip", c.Tag, channel, target)] {
				return nil, fmt.Errorf("incomplete device release")
			}
		}
	}
	if len(seen) != 10 && len(seen) != 12 {
		return nil, fmt.Errorf("incomplete Android release")
	}
	return &c, nil
}

// Resolve never substitutes a channel, version or architecture.
func (c *Catalog) Resolve(tag, channel, platform, arch, mirror string) (Download, error) {
	if channel == "" {
		channel = "classic"
	}
	if mirror != "" && !mirrorBase.MatchString(mirror) {
		return Download{}, fmt.Errorf("invalid device mirror base")
	}
	for _, a := range c.Archives {
		if c.Tag == tag && a.Channel == channel && a.Platform == platform && a.Arch == arch {
			suffix := "/" + tag + "/" + a.Name
			d := Download{Archive: a, URL: releaseBase + tag + "/" + a.Name}
			if mirror != "" {
				d.Mirror = mirror + suffix
			}
			return d, nil
		}
	}
	return Download{}, fmt.Errorf("device archive unavailable for %s %s %s/%s", tag, channel, platform, arch)
}
