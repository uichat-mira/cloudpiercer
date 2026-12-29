package main

import (
	"context"
	"crypto/sha256"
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
	"github.com/uichat-mira/cloudpiercer/internal/localprovider"
)

var errDeviceLockBusy = errors.New("paired device already running")

func lockPairedDevice(dir string) (*os.File, error) {
	return lockDeviceFile(filepath.Join(dir, "device.lock"))
}

// Service commands must serialize separately from the long-lived device.
func lockService(pair string) (*os.File, error) {
	return lockDeviceFile(filepath.Join(pair, "service.lock"))
}

type serviceSpec struct {
	Name, Pair, Config, Binary string
}

func serviceName(pair string) string {
	if runtime.GOOS == "windows" {
		pair = strings.ToLower(pair)
	}
	sum := sha256.Sum256([]byte(pair))
	return fmt.Sprintf("cloudpiercer-device-%x", sum[:8])
}

func deviceService(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("device-service install|start|stop|status|update|uninstall -paired-dir PATH [-dc-config PATH]")
	}
	if os.Geteuid() == 0 {
		return errors.New("run as the device user, not root")
	}
	action := args[0]
	switch action {
	case "install", "start", "stop", "status", "update", "uninstall":
	default:
		return errors.New("unknown device-service action")
	}
	f := flag.NewFlagSet("device-service "+action, flag.ContinueOnError)
	paired := f.String("paired-dir", "", "absolute existing pairing directory")
	config := f.String("dc-config", "", "absolute managed DC config (install only)")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || !filepath.IsAbs(*paired) || (action != "install" && *config != "") {
		return errors.New("absolute paired-dir required; dc-config is for install")
	}
	pair, err := filepath.EvalSymlinks(*paired)
	if err != nil {
		return err
	}
	if strings.ContainsAny(pair, "\r\n") {
		return errors.New("invalid pairing path")
	}
	spec := serviceSpec{Name: serviceName(pair), Pair: pair}
	dir := filepath.Join(pair, ".cloudpiercer-service")
	name := "cloudpiercer"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	spec.Binary = filepath.Join(dir, name)
	manifest := filepath.Join(dir, "service.json")
	if err := checkPrivatePath(pair); err != nil {
		return err
	}
	if action != "status" {
		lock, err := lockService(pair)
		if err != nil {
			return fmt.Errorf("service operation lock: %w", err)
		}
		defer lock.Close()
	}
	source, err := deviceExecutable()
	if err != nil {
		return err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	if action == "install" {
		if !filepath.IsAbs(*config) {
			return errors.New("install requires absolute dc-config")
		}
		spec.Config, err = filepath.EvalSymlinks(*config)
		if err != nil {
			return err
		}
		if err = validateService(ctx, spec, source); err != nil {
			return err
		}
		if err := requireDeviceStopped(pair); err != nil {
			return err
		}
		if err = createPrivateDir(dir); err != nil {
			return err
		}
		if err = copyExecutable(source, spec.Binary); err != nil {
			return err
		}
		b, err := json.Marshal(struct{ Config string }{spec.Config})
		if err != nil {
			return err
		}
		if err = writeServiceFile(manifest, b); err != nil {
			return err
		}
		if err := nativeService(ctx, action, spec); err != nil {
			return err
		}
		return waitServiceProcess(ctx, spec, true)
	}
	if err := checkPrivatePath(dir); err != nil {
		return err
	}
	if err := checkPrivatePath(manifest); err != nil {
		return err
	}
	b, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	var m struct{ Config string }
	if len(b) > 8192 || json.Unmarshal(b, &m) != nil || !filepath.IsAbs(m.Config) {
		return errors.New("invalid service manifest")
	}
	spec.Config = m.Config
	if action == "update" {
		if strings.EqualFold(source, spec.Binary) {
			return errors.New("run update from the extracted new candidate, not the installed binary")
		}
		if err := validateService(ctx, spec, source); err != nil {
			return err
		}
		if err := checkPrivatePath(spec.Binary); err != nil {
			return err
		}
		return updateService(ctx, spec, source)
	}
	if action == "start" {
		if err := checkPrivatePair(pair); err != nil {
			return err
		}
		if err := checkPrivatePath(spec.Binary); err != nil {
			return err
		}
		if err := nativeRun(ctx, spec.Binary, "device-check", "-dc-config", spec.Config, "-paired-dir", spec.Pair); err != nil {
			return err
		}
	}
	if action == "uninstall" && strings.EqualFold(source, spec.Binary) {
		return errors.New("run uninstall from the portable candidate, not the installed binary")
	}
	if err := nativeService(ctx, action, spec); err != nil {
		return err
	}
	if action == "start" {
		return waitServiceProcess(ctx, spec, true)
	}
	if action == "stop" || action == "uninstall" {
		if err := waitServiceProcess(ctx, spec, false); err != nil {
			return err
		}
	}
	if action == "uninstall" {
		return os.RemoveAll(dir)
	}
	return nil
}

func validateService(ctx context.Context, s serviceSpec, source string) error {
	if err := checkPrivatePair(s.Pair); err != nil {
		return err
	}
	if strings.ContainsAny(s.Config+source, "\r\n") {
		return errors.New("invalid service path")
	}
	if nativeDeviceCandidate() {
		if err := deviceCheck(ctx, []string{"-dc-config", s.Config, "-paired-dir", s.Pair}); err != nil {
			return err
		}
		return localprovider.CheckDevice(s.Config, source, s.Pair)
	}
	// The login service does not inherit the interactive version manager.
	var raw struct{ Node string }
	b, err := os.ReadFile(s.Config)
	if err != nil {
		return err
	}
	if len(b) > 1<<20 || json.Unmarshal(b, &raw) != nil || !filepath.IsAbs(raw.Node) {
		return errors.New("service requires explicit stable absolute node in dc-config")
	}
	if err := deviceCheck(ctx, []string{"-dc-config", s.Config, "-paired-dir", s.Pair}); err != nil {
		return err
	}
	// Pair directory (including installed executable) must be outside grants.
	_, err = dc.Load(s.Config, source, s.Pair)
	return err
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

// Update changes only the managed executable, never identity, provider or grant.
// Keep an exact previous executable as an explicit rollback candidate.
func updateService(ctx context.Context, s serviceSpec, source string) error {
	stage := s.Binary + ".candidate"
	if err := copyExecutable(source, stage); err != nil {
		return err
	}
	defer os.Remove(stage)
	backup := fmt.Sprintf("%s.previous-%d", s.Binary, time.Now().UnixNano())
	if runtime.GOOS == "windows" {
		backup += ".exe"
	}
	if err := replaceService(ctx, s, []replacement{{s.Binary, stage, backup}}); err != nil {
		return err
	}
	fmt.Printf("DEVICE_UPDATE_STARTED previous=%q (native start accepted; verify actual connection)\n", backup)
	return nil
}

type replacement struct{ live, stage, backup string }

func swapFiles(files []replacement) (func() error, error) {
	moved := 0
	undo := func() error {
		var result error
		for i := moved - 1; i >= 0; i-- {
			f := files[i]
			if err := os.Rename(f.backup, f.live); err != nil {
				result = errors.Join(result, err)
			}
		}
		return result
	}
	for _, f := range files {
		if err := os.Rename(f.live, f.backup); err != nil {
			return undo, err
		}
		moved++
		if err := os.Rename(f.stage, f.live); err != nil {
			return undo, err
		}
	}
	return undo, nil
}

func startAndCheck(ctx context.Context, s serviceSpec) error {
	if err := nativeService(ctx, "start", s); err != nil {
		return err
	}
	return waitServiceProcess(ctx, s, true)
}

func stopAndCheck(ctx context.Context, s serviceSpec) error {
	if err := nativeService(ctx, "stop", s); err != nil {
		return err
	}
	return waitServiceProcess(ctx, s, false)
}

// Never reuse a cancelled update context to recover the original service.
func replaceService(ctx context.Context, s serviceSpec, files []replacement) error {
	recoverCtx := context.WithoutCancel(ctx)
	if err := stopAndCheck(ctx, s); err != nil {
		return errors.Join(err, startAndCheck(recoverCtx, s))
	}
	undo, err := swapFiles(files)
	if err == nil {
		err = startAndCheck(ctx, s)
		if err == nil {
			return nil
		}
		if stop := stopAndCheck(recoverCtx, s); stop != nil {
			return errors.Join(err, stop)
		}
	}
	if restore := undo(); restore != nil {
		return errors.Join(err, fmt.Errorf("restore failed; retain backups: %w", restore))
	}
	if restart := startAndCheck(recoverCtx, s); restart != nil {
		return errors.Join(err, fmt.Errorf("previous service restart failed: %w", restart))
	}
	return fmt.Errorf("previous files restored and service running: %w", err)
}

// Native start/stop acceptance is not proof of a running or terminated
// process. The same OS lock used by device mode is the local process gate.
func requireDeviceStopped(pair string) error {
	f, err := lockPairedDevice(pair)
	if err != nil {
		return err
	}
	return f.Close()
}

func waitServiceProcess(ctx context.Context, s serviceSpec, running bool) error {
	deadline := time.Now().Add(25 * time.Second)
	stable := 0
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, err := lockPairedDevice(s.Pair)
		if err != nil && !errors.Is(err, errDeviceLockBusy) {
			return err
		}
		locked := errors.Is(err, errDeviceLockBusy)
		if f != nil {
			f.Close()
		}
		if locked == running {
			stable++
		} else {
			stable = 0
		}
		if stable >= 6 {
			if !running {
				return nil
			}
			if err := nativeService(ctx, "check-running", s); err == nil {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("device process did not settle to running=%t; check native status and service logs", running)
}

func nativeOutput(ctx context.Context, exe string, args ...string) (string, error) {
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(call, exe, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", exe, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func nativeRun(ctx context.Context, exe string, args ...string) error {
	out, err := nativeOutput(ctx, exe, args...)
	if err == nil && strings.TrimSpace(out) != "" {
		fmt.Print(out)
	}
	return err
}

func writeServiceFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func checkPrivatePair(dir string) error {
	for _, rel := range []string{".", "credentials", "credentials/device.key", "credentials/device.pem", "credentials/ca.pem", "credentials/pair.json"} {
		if err := checkPrivatePath(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			return fmt.Errorf("private pairing path %s: %w", rel, err)
		}
	}
	return nil
}
