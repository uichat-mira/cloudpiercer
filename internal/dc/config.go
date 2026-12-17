// Package dc owns the lifecycle and local grant of the pinned DC stdio provider.
package dc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const Version = "0.3.5"

type Config struct {
	Entry              string   `json:"entry"`
	Node               string   `json:"node"`
	StateDir           string   `json:"state_dir"`
	AllowedDirectories []string `json:"allowed_directories"`
	Tools              []string `json:"tools"`
	AllowHostExecution bool     `json:"allow_host_execution"`
	WorkingDirectory   string   `json:"working_directory,omitempty"`
	ExecutionPath      string   `json:"execution_path,omitempty"`
	nativeOnly         bool
}

var fileTools = []string{"read_file", "read_multiple_files", "write_file", "create_directory", "list_directory", "move_file", "get_file_info", "edit_block", "start_search", "get_more_search_results", "stop_search", "list_searches"}

// The trusted-host grant includes DC's non-reporting host-wide tools.
// The provider environment independently disables outbound telemetry.
var nativeHostTools = []string{"start_process", "read_process_output", "interact_with_process", "force_terminate", "list_sessions", "list_processes", "kill_process"}
var hostTools = append(slices.Clone(nativeHostTools), "get_config", "set_config_value", "get_usage_stats", "get_recent_tool_calls", "write_pdf")

// NativeGrantTools is the REL-014 native catalog, not the legacy 24-tool grant.
func NativeGrantTools(host bool) []string {
	tools := slices.Clone(fileTools)
	if host {
		tools = append(tools, nativeHostTools...)
	}
	return tools
}

// GrantTools returns the existing explicit tool catalog for a new operator-selected grant.
func GrantTools(host bool) []string {
	tools := slices.Clone(fileTools)
	if host {
		tools = append(tools, hostTools...)
	}
	return tools
}

func canonical(path string, dir bool) (string, error) {
	return canonicalWithStat(path, dir, os.Stat, false)
}

// Only the opt-in local filesystem path retains the directory it inspects.
// Both loaders run the same type, overlap and tool checks.
func canonicalWithStat(path string, dir bool, stat func(string) (os.FileInfo, error), allowRoot bool) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("absolute local path required")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := stat(real)
	if err != nil {
		return "", err
	}
	if dir && !info.IsDir() || !dir && !info.Mode().IsRegular() {
		return "", errors.New("unexpected path type")
	}
	if dir && filepath.Dir(real) == real && !allowRoot {
		return "", errors.New("filesystem root not permitted")
	}
	return real, nil
}
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func Load(path string, protected ...string) (Config, error) {
	cfg, err := load(path, os.Stat, nil, false, protected...)
	if err != nil {
		return Config{}, err
	}
	if err := cfg.validateWorkingDirectory(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func load(path string, statAllowed func(string) (os.FileInfo, error), configured *[]string, allowNative bool, protected ...string) (Config, error) {
	var cfg Config
	if !filepath.IsAbs(path) {
		return cfg, errors.New("absolute dc-config required")
	}
	f, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return cfg, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return cfg, errors.New("DC config must be a regular file at most 1 MiB")
	}
	d := json.NewDecoder(io.LimitReader(f, (1<<20)+1))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return cfg, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return cfg, errors.New("unexpected trailing DC config")
	}
	cfg.nativeOnly = allowNative && cfg.Entry == "" && cfg.Node == ""
	if configured != nil {
		*configured = slices.Clone(cfg.AllowedDirectories)
	}
	if err := cfg.validateGrantWithStat(statAllowed, append(protected, path)...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
func (c *Config) validateGrantWithStat(statAllowed func(string) (os.FileInfo, error), protected ...string) error {
	var err error
	var root string
	if !c.nativeOnly {
		c.Entry, err = installedEntry(c.Entry)
		if err != nil {
			return err
		}
		root = filepath.Dir(filepath.Dir(c.Entry))
	}
	c.StateDir, err = canonical(c.StateDir, true)
	if err != nil {
		return fmt.Errorf("state directory: %w", err)
	}
	if !c.nativeOnly {
		if c.Node == "" {
			c.Node, err = exec.LookPath("node")
			if err != nil {
				return err
			}
		}
		c.Node, err = canonical(c.Node, false)
		if err != nil {
			return fmt.Errorf("node: %w", err)
		}
	}
	if len(c.AllowedDirectories) == 0 || len(c.Tools) == 0 {
		return errors.New("explicit nonempty directories and tool grants required")
	}
	seen := map[string]bool{}
	for i, path := range c.AllowedDirectories {
		dir, err := canonicalWithStat(path, true, statAllowed, c.nativeOnly)
		if err != nil {
			return fmt.Errorf("allowed directory: %w", err)
		}
		if seen[dir] {
			return errors.New("duplicate allowed directory")
		}
		seen[dir] = true
		if (!c.nativeOnly && within(dir, c.StateDir)) || within(c.StateDir, dir) || (!c.nativeOnly && (within(dir, root) || within(root, dir) || within(dir, c.Node))) {
			return errors.New("allowed directory overlaps provider state or executable")
		}
		for _, path := range protected {
			if path == "" {
				continue
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			real, err := filepath.EvalSymlinks(abs)
			if err != nil {
				return err
			}
			if within(real, dir) || (!c.nativeOnly && within(dir, real)) {
				return errors.New("allowed directory includes device configuration or credential")
			}
		}
		c.AllowedDirectories[i] = dir
	}
	if strings.ContainsRune(c.ExecutionPath, 0) {
		return errors.New("execution_path contains NUL")
	}
	seen = map[string]bool{}
	for _, tool := range c.Tools {
		if seen[tool] {
			return errors.New("duplicate tool grant")
		}
		seen[tool] = true
		if slices.Contains(fileTools, tool) {
			continue
		}
		if c.AllowHostExecution && slices.Contains(hostTools, tool) {
			continue
		}
		return fmt.Errorf("tool %q is not permitted by this local grant", tool)
	}
	return nil
}

func (c *Config) validateWorkingDirectory() error {
	// The initial working directory is independent of the file grant. For a
	// file-only device it must be inside that grant; host execution already
	// runs with the OS user's permissions.
	if c.WorkingDirectory == "" {
		c.WorkingDirectory = c.AllowedDirectories[0]
	}
	var err error
	c.WorkingDirectory, err = canonicalWithStat(c.WorkingDirectory, true, os.Stat, c.nativeOnly)
	if err != nil {
		return fmt.Errorf("working directory: %w", err)
	}
	if within(c.StateDir, c.WorkingDirectory) || (!c.nativeOnly && within(filepath.Dir(filepath.Dir(c.Entry)), c.WorkingDirectory)) {
		return errors.New("working directory overlaps private provider state or installation")
	}
	if !c.AllowHostExecution && !slices.ContainsFunc(c.AllowedDirectories, func(dir string) bool { return within(dir, c.WorkingDirectory) }) {
		return errors.New("working directory outside file grant")
	}
	return nil
}

func (c Config) CheckNode(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Node, "--version")
	cmd.Env = providerEnv(c.StateDir, c.ExecutionPath)
	b, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("Node version check: %w", err)
	}
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(string(b)), "v"), ".")
	if len(parts) != 3 {
		return errors.New("unexpected Node version")
	}
	major, e1 := strconv.Atoi(parts[0])
	minor, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || major < 22 || major == 22 && minor < 12 {
		return errors.New("Desktop Commander requires Node >=22.12")
	}
	return nil
}

// ExecutionEnvironment supplies OS user settings and the configured toolchain
// PATH without injecting service credentials or DC-specific configuration.
func (c Config) ExecutionEnvironment(home string) []string {
	env := make([]string, 0)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "CLOUDPIERCER_") || strings.HasPrefix(key, "CP_") || key == "HOME" || key == "USERPROFILE" || (key == "PATH" && c.ExecutionPath != "") {
			continue
		}
		env = append(env, item)
	}
	if c.ExecutionPath != "" {
		env = append(env, "PATH="+c.ExecutionPath)
	}
	return append(env, "HOME="+home, "USERPROFILE="+home)
}

func providerEnv(home, executionPath string) []string {
	// Phase one needs a private HOME for DC configuration and history.
	return append(executionEnv(home, executionPath), "DESKTOP_COMMANDER_DISABLE_TELEMETRY=1", "DC_FLAG_URL=http://127.0.0.1:1/disabled")
}

func executionEnv(home, executionPath string) []string {
	temp := os.TempDir()
	env := []string{"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + temp, "TEMP=" + temp, "TMP=" + temp}
	for _, name := range []string{"SystemRoot", "WINDIR", "ComSpec", "PATHEXT", "LANG", "LC_ALL", "LC_CTYPE", "SHELL", "SystemDrive", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "CommonProgramFiles", "PSModulePath"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	// Only the operator's explicit toolchain PATH, not arbitrary service
	// environment or credentials, is inherited by DC and its children.
	if executionPath != "" {
		env = append(env, "PATH="+executionPath)
	} else if path, ok := os.LookupEnv("PATH"); ok {
		env = append(env, "PATH="+path)
	}
	return env
}
