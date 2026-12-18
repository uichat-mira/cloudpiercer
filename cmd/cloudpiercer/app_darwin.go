package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/uichat-mira/cloudpiercer/internal/webui"
)

const macAppName = "穿云 Cloudpiercer.app"
const macInfo = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleName</key><string>穿云 Cloudpiercer</string>
<key>CFBundleDisplayName</key><string>穿云 Cloudpiercer</string>
<key>CFBundleIdentifier</key><string>io.tomz.cloudpiercer.device</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleExecutable</key><string>cloudpiercer</string>
<key>CFBundleIconFile</key><string>Cloudpiercer.icns</string>
<key>CFBundleVersion</key><string>1</string>
<key>LSUIElement</key><true/>
<key>NSDesktopFolderUsageDescription</key><string>允许穿云在你授权的范围内处理桌面文件。</string>
<key>NSDocumentsFolderUsageDescription</key><string>允许穿云在你授权的范围内处理文稿。</string>
<key>NSDownloadsFolderUsageDescription</key><string>允许穿云在你授权的范围内处理下载文件。</string>
</dict></plist>`

func macBundle(s serviceSpec) string {
	return filepath.Join(filepath.Dir(s.Binary), macAppName)
}

// ICNS ic09 stores the original 512px PNG without recompression.
func macIcon() ([]byte, error) {
	png, err := webui.AppIconPNG()
	if err != nil {
		return nil, err
	}
	header := []byte("icns0000ic090000")
	binary.BigEndian.PutUint32(header[4:], uint32(len(png)+16))
	binary.BigEndian.PutUint32(header[12:], uint32(len(png)+8))
	return append(header, png...), nil
}

func ensureMacBundle(ctx context.Context, s serviceSpec) error {
	app := macBundle(s)
	parent := filepath.Dir(app)
	in, err := os.Open(s.Binary)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, in)
	if err = errors.Join(err, in.Close()); err != nil {
		return err
	}
	hash := h.Sum(nil)
	if b, err := os.ReadFile(filepath.Join(app, "Contents", "Resources", "source.sha256")); err == nil && bytes.Equal(b, hash) {
		return nativeRun(ctx, "/usr/bin/codesign", "--verify", "--strict", app)
	}
	tmp, err := os.MkdirTemp(parent, ".bundle-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	stage := filepath.Join(tmp, macAppName)
	contents := filepath.Join(stage, "Contents")
	for _, dir := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(contents, dir), 0700); err != nil {
			return err
		}
	}
	icon, err := macIcon()
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{
		"Info.plist":                  []byte(macInfo),
		"Resources/Cloudpiercer.icns": icon,
		"Resources/source.sha256":     hash,
	} {
		if err := writeServiceFile(filepath.Join(contents, name), data); err != nil {
			return err
		}
	}
	if err := copyExecutable(s.Binary, filepath.Join(contents, "MacOS", "cloudpiercer")); err != nil {
		return err
	}
	if err := nativeRun(ctx, "/usr/bin/codesign", "--force", "--sign", "-", "--timestamp=none", stage); err != nil {
		return err
	}
	if err := nativeRun(ctx, "/usr/bin/codesign", "--verify", "--strict", stage); err != nil {
		return err
	}
	previous := filepath.Join(tmp, "previous.app")
	if err := os.Rename(app, previous); err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		return os.Rename(stage, app)
	}
	if err := os.Rename(stage, app); err != nil {
		return errors.Join(err, os.Rename(previous, app))
	}
	return nil
}

func macShortcut(s serviceSpec, home string) string {
	if s.Pair != filepath.Join(home, "Library", "Application Support", "Cloudpiercer", "pair") {
		return ""
	}
	return filepath.Join(home, "Applications", macAppName)
}

func installMacShortcut(s serviceSpec, home string) error {
	link := macShortcut(s, home)
	if link == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		return err
	}
	if target, err := os.Readlink(link); err == nil && target == macBundle(s) {
		return nil
	}
	if err := os.Symlink(macBundle(s), link); err != nil {
		return fmt.Errorf("cannot create Finder shortcut %s: %w", link, err)
	}
	fmt.Println("穿云 Cloudpiercer · 双击查看文件访问权限说明：", link)
	return nil
}

func removeMacShortcut(s serviceSpec, home string) error {
	link := macShortcut(s, home)
	if link != "" {
		if target, err := os.Readlink(link); err == nil && target == macBundle(s) {
			return os.Remove(link)
		}
	}
	return nil
}

func init() {
	if len(os.Args) != 1 {
		return
	}
	exe, err := os.Executable()
	if err != nil || filepath.Base(exe) != "cloudpiercer" || filepath.Base(filepath.Dir(exe)) != "MacOS" || filepath.Base(filepath.Dir(filepath.Dir(exe))) != "Contents" {
		return
	}
	button, err := exec.Command("/usr/bin/osascript", "-e", `button returned of (display dialog "穿云使用后台服务。访问桌面、文稿或下载目录受限时，请在「隐私与安全性 → 文件与文件夹」中打开所需权限。\n\n更改后可在终端运行 cloudpiercer restart。只有需要访问整个磁盘时，才考虑完全磁盘访问权限。" with title "穿云 Cloudpiercer" buttons {"关闭", "显示应用", "文件与文件夹"} default button "文件与文件夹")`).Output()
	if err == nil {
		switch string(bytes.TrimSpace(button)) {
		case "文件与文件夹":
			err = exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders").Run()
		case "显示应用":
			err = exec.Command("/usr/bin/open", "-R", filepath.Dir(filepath.Dir(filepath.Dir(exe)))).Run()
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
