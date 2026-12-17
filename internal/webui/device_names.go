package webui

import (
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/deviceinfo"
)

func (d Device) Platform() string {
	name := map[string]string{"darwin": "macOS", "windows": "Windows", "linux": "Linux", "android": "Android"}[d.OS]
	if name == "" {
		if !d.Bound {
			return "等待配对"
		}
		return "已连接设备"
	}
	if d.Arch != "" {
		return name + " · " + strings.ToUpper(d.Arch)
	}
	return name
}

// Labels belong to this render. The same device may have a namesake
// in one selection but not in another.
func (p *Page) prepareLabels() {
	if len(p.Devices) == 0 {
		return
	}
	groups := make(map[string][]string)
	for _, d := range p.Devices {
		if d.Name != "" {
			groups[d.Name] = append(groups[d.Name], d.ID)
		}
	}
	p.deviceLabels = make(map[string]string, len(p.Devices))
	for name, ids := range groups {
		if len(ids) == 1 {
			p.deviceLabels[ids[0]] = name
			continue
		}
		width := suffixWidth(ids)
		for _, id := range ids {
			p.deviceLabels[id] = name + " · " + id[max(0, len(id)-width):]
		}
	}
}

// IDs are ASCII. Use the shortest common width that distinguishes the group.
func suffixWidth(ids []string) int {
	longest := 0
	for _, id := range ids {
		longest = max(longest, len(id))
	}
	for width := deviceinfo.ShortIDLength; width < longest; width++ {
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			seen[id[max(0, len(id)-width):]] = true
		}
		if len(seen) == len(ids) {
			return width
		}
	}
	return longest
}

func (p Page) DeviceSuffix(d Device) string {
	if d.Name == "" {
		return ""
	}
	return strings.TrimPrefix(p.DeviceLabel(d.ID), d.Name)
}

func (p Page) DeviceLabel(id string) string {
	if s := p.deviceLabels[id]; s != "" {
		return s
	}
	return id
}
