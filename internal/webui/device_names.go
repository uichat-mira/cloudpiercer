package webui

import "strings"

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

// Use the shortest distinguishing suffix of at least eight characters.
// IDs are ASCII. A suffix is for display only, never a submitted value.
func (p *Page) prepareLabels() {
	groups := map[string][]string{}
	for _, d := range p.Devices {
		groups[d.Name] = append(groups[d.Name], d.ID)
	}
	p.DeviceLabels = make(map[string]string, len(p.Devices))
	for name, ids := range groups {
		width := 8
		if len(ids) > 1 {
			for {
				seen := map[string]bool{}
				for _, id := range ids {
					seen[id[max(0, len(id)-width):]] = true
				}
				if len(seen) == len(ids) || width >= 64 {
					break
				}
				width++
			}
		}
		for _, id := range ids {
			label := name
			if label == "" {
				label = id
			} else if len(ids) > 1 {
				label += " · " + id[max(0, len(id)-width):]
			}
			p.DeviceLabels[id] = label
		}
	}
	for i, d := range p.Devices {
		p.Devices[i].Label = p.DeviceLabels[d.ID]
		if d.Name != "" {
			p.Devices[i].Suffix = strings.TrimPrefix(p.Devices[i].Label, d.Name)
		}
	}
}
func (p Page) DeviceLabel(id string) string {
	if s := p.DeviceLabels[id]; s != "" {
		return s
	}
	return id
}
