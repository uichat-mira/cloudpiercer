package webui

// AppIconPNG returns the same 512px brand asset used by the web manifest.
func AppIconPNG() ([]byte, error) {
	return assets.ReadFile("assets/cloudpiercer-icon-512.png")
}
