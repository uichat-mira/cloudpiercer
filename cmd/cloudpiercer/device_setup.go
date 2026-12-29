package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

// setup is a first-install convenience over the existing provider, pairing and
// native service commands. It never changes an existing installation.
func deviceSetup(ctx context.Context, args []string) error {
	return setupInstallation(ctx, args, false)
}

func setupInstallation(ctx context.Context, args []string, foreground bool) error {
	f := flag.NewFlagSet("device-setup", flag.ContinueOnError)
	root := f.String("dir", "", "new private installation directory (default: user config/Cloudpiercer)")
	server := f.String("server", "", "server HTTPS origin")
	scope := f.String("workspace", "", "restrict file access to one existing directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || os.Geteuid() == 0 {
		return errors.New("run setup as the device user, not root")
	}
	if *root == "" {
		path, err := defaultDeviceRoot()
		if err != nil {
			return err
		}
		*root = path
	}
	if !filepath.IsAbs(*root) {
		return errors.New("installation directory must be absolute")
	}
	if _, err := os.Lstat(*root); !os.IsNotExist(err) {
		return fmt.Errorf("installation path already exists or cannot be checked: %s; preserve existing identity and use the documented service commands", *root)
	}
	var node, npm string
	var err error
	if !nativeDeviceCandidate() {
		node, err = exec.LookPath("node")
		if err != nil {
			return errors.New("install Node.js >=22.12 with npm from https://nodejs.org/ and reopen your terminal")
		}
		node, err = filepath.EvalSymlinks(node)
		if err != nil {
			return err
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		if err := (dc.Config{Node: node, StateDir: home, ExecutionPath: os.Getenv("PATH")}).CheckNode(ctx); err != nil {
			return err
		}
		npm, err = setupNPM(node)
		if err != nil {
			return err
		}
	}
	in := bufio.NewReader(os.Stdin)
	origin := *server
	var dirs []string
	var workspace string
	if nativeDeviceCandidate() {
		dirs, workspace, err = nativeDirectories(*scope, runtime.GOOS)
		if err != nil {
			return err
		}
	} else {
		origin, err = setupPrompt(in, "Server HTTPS origin [https://cloud-piercer.tomzlab.cn]: ")
		if err != nil {
			return err
		}
		workspace, err = setupPrompt(in, "Absolute existing directory to grant to agents: ")
		if err != nil {
			return err
		}
		workspace, err = setupWorkspace(workspace, *root)
		if err != nil {
			return err
		}
		dirs = []string{workspace}
	}
	if origin == "" {
		origin = "https://cloud-piercer.tomzlab.cn"
	}
	if _, err = pairOrigin(origin); err != nil {
		return err
	}
	prompt := "Grant all 24 non-reporting tools including host execution? [y/N]: "
	if nativeDeviceCandidate() {
		fmt.Printf("Server: %s\nFile access: %s (read and write as your OS user). Shell and process access is independent.\n", origin, strings.Join(dirs, ", "))
		prompt = "Grant all native tools including shell execution and process termination? [y/N]: "
	} else {
		fmt.Println("File tools can read and modify the chosen directory. Host tools (shell, processes, provider configuration/history and PDF) run with your OS user's access, not a directory sandbox.")
	}
	answer, err := setupPrompt(in, prompt)
	if err != nil {
		return err
	}
	host := strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
	fmt.Printf("Install into %s; grant %s; host execution=%t\n", *root, strings.Join(dirs, ", "), host)
	answer, err = setupPrompt(in, "Proceed with installation and pairing? [y/N]: ")
	if err != nil {
		return err
	}
	if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
		return errors.New("installation cancelled")
	}
	if nativeDeviceCandidate() && runtime.GOOS == "android" && *scope == "" {
		if err = ensureTermuxWorkspace(workspace); err != nil {
			return err
		}
	}
	if err = os.MkdirAll(filepath.Dir(*root), 0700); err != nil {
		return err
	}
	if err = createPrivateDir(*root); err != nil {
		return err
	}
	fmt.Printf("Installation files: %s (retained on failure; do not delete a paired identity)\n", *root)
	provider, state, pair := filepath.Join(*root, "provider"), filepath.Join(*root, "state"), filepath.Join(*root, "pair")
	installDirs := []string{state}
	if !nativeDeviceCandidate() {
		installDirs = append(installDirs, provider)
	}
	for _, dir := range installDirs {
		if err = createPrivateDir(dir); err != nil {
			return err
		}
	}
	binary, err := deviceExecutable()
	if err != nil {
		return err
	}
	exeName := "cloudpiercer"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	portable := filepath.Join(*root, exeName)
	if err = copyExecutable(binary, portable); err != nil {
		return err
	}
	entry := ""
	tools := dc.NativeGrantTools(host)
	if !nativeDeviceCandidate() {
		tools = dc.GrantTools(host)
		if err = os.WriteFile(filepath.Join(provider, "package.json"), []byte("{\"name\":\"cloudpiercer-provider\",\"private\":true}\n"), 0600); err != nil {
			return err
		}
		installCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(installCtx, node, npm, "install", "--save-exact", "--no-audit", "--no-fund", "@wonderwhy-er/desktop-commander@"+dc.Version)
		cmd.Dir, cmd.Stdout, cmd.Stderr = provider, os.Stdout, os.Stderr
		// Match the existing dedicated provider installation: do not fetch browsers during npm install.
		cmd.Env = append(os.Environ(), "PUPPETEER_SKIP_DOWNLOAD=true", "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1")
		if err = cmd.Run(); err != nil {
			return fmt.Errorf("install pinned DC: %w", err)
		}
		entry = filepath.Join(provider, "node_modules", "@wonderwhy-er", "desktop-commander", "dist", "index.js")
		if err = dc.PrepareEntry(entry); err != nil {
			return err
		}
	}
	cfg := dc.Config{Entry: entry, Node: node, StateDir: state, AllowedDirectories: dirs, Tools: tools, AllowHostExecution: host, WorkingDirectory: workspace, ExecutionPath: os.Getenv("PATH")}
	body, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	config := filepath.Join(*root, "dc.json")
	if err = writeServiceFile(config, body); err != nil {
		return err
	}
	if err = deviceCheck(ctx, []string{"-dc-config", config}); err != nil {
		return err
	}
	if err = pairClient(ctx, []string{"-url", origin, "-dir", pair}); err != nil {
		return fmt.Errorf("pairing failed; inspect the account/device state before retrying: %w", err)
	}
	if foreground {
		return nil
	}
	fmt.Printf("If service installation fails, retry with: %q device-service install -paired-dir %q -dc-config %q\n", portable, pair, config)
	if err = deviceService(ctx, []string{"install", "-paired-dir", pair, "-dc-config", config}); err != nil {
		return err
	}
	fmt.Printf("Native service started. Check device online status and actual MCP tool calls on %s.\nStatus: %q device-service status -paired-dir %q\n", origin, portable, pair)
	return nil
}

func setupPrompt(in *bufio.Reader, label string) (string, error) {
	fmt.Print(label)
	line, err := in.ReadString('\n')
	if err != nil {
		if err == io.EOF {
			return "", errors.New("interactive setup requires a terminal")
		}
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func setupWorkspace(path, root string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("an absolute workspace is required")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() || filepath.Dir(real) == real {
		return "", errors.New("workspace must be an existing directory other than a filesystem root")
	}
	// Resolve the existing ancestor of a not-yet-created installation path.
	parent := filepath.Clean(root)
	var parts []string
	for {
		if _, err := os.Stat(parent); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parts = append([]string{filepath.Base(parent)}, parts...)
		parent = filepath.Dir(parent)
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	target := filepath.Join(append([]string{parent}, parts...)...)
	for _, pair := range [][2]string{{real, target}, {target, real}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return "", errors.New("workspace overlaps installation files; choose a separate directory")
		}
	}
	return real, nil
}

func setupNPM(node string) (string, error) {
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = append(candidates, filepath.Join(filepath.Dir(node), "node_modules", "npm", "bin", "npm-cli.js"))
	} else if path, err := exec.LookPath("npm"); err == nil {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			candidates = append(candidates, real)
		}
	}
	candidates = append(candidates, filepath.Join(filepath.Dir(node), "..", "lib", "node_modules", "npm", "bin", "npm-cli.js"))
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && filepath.Base(path) == "npm-cli.js" {
			return path, nil
		}
	}
	return "", errors.New("npm CLI not found; install Node.js with npm from https://nodejs.org/")
}

// New installations capture the owner's chosen roots. Upgrades reuse the stored grant.
func nativeDirectories(scope, goos string) ([]string, string, error) {
	if scope != "" {
		if !filepath.IsAbs(scope) {
			return nil, "", errors.New("workspace must be absolute")
		}
		dir, err := filepath.EvalSymlinks(scope)
		if err != nil {
			return nil, "", err
		}
		info, err := os.Stat(dir)
		if err != nil {
			return nil, "", err
		}
		if !info.IsDir() {
			return nil, "", errors.New("workspace must be a directory")
		}
		return []string{dir}, dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", err
	}
	if goos == "android" {
		// Android can deny open("/") even when the app can access its home.
		if !filepath.IsAbs(home) {
			return nil, "", errors.New("Termux HOME must be absolute")
		}
		dir := filepath.Join(home, "workspace")
		return []string{dir}, dir, nil
	}
	if goos != "windows" {
		return []string{"/"}, home, nil
	}
	var roots []string
	for drive := 'A'; drive <= 'Z'; drive++ {
		root := string(drive) + ":" + string(filepath.Separator)
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			roots = append(roots, root)
		}
	}
	return roots, home, nil
}

// Never follow a pre-existing link to a different grant than the one shown.
func ensureTermuxWorkspace(dir string) error {
	if err := os.Mkdir(dir, 0700); !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a directory, not a link or file; use -workspace to select another directory", dir)
	}
	return nil
}
