package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
	"github.com/uichat-mira/cloudpiercer/internal/devicerelease"
)

func channelOf(c dc.Config) string {
	if c.Node == "" && c.Entry == "" {
		return "native"
	}
	return "classic"
}

func targetConfig(raw []byte, channel string, migrate bool) ([]byte, error) {
	var cfg dc.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if channel == channelOf(cfg) {
		return raw, nil
	}
	if channel != "native" {
		return nil, errors.New("use -rollback with an existing Classic snapshot; no DC runtime will be installed automatically")
	}
	var missing []string
	supported := dc.NativeGrantTools(cfg.AllowHostExecution)
	for _, tool := range cfg.Tools {
		if !slices.Contains(supported, tool) {
			missing = append(missing, tool)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("Native cannot preserve these grants: %s; Classic unchanged", strings.Join(missing, ", "))
	}
	if !migrate {
		return nil, errors.New("Classic to Native requires -channel native -migrate; existing directories, tools and host permission will be preserved")
	}
	cfg.Node, cfg.Entry = "", ""
	return json.Marshal(cfg)
}

func sameGrant(a, b dc.Config) bool {
	a.Node, a.Entry, b.Node, b.Entry = "", "", "", ""
	return reflect.DeepEqual(a, b)
}

func releaseUpdate(ctx context.Context, args []string) error {
	var source devicerelease.Source
	f := flag.NewFlagSet("update", flag.ContinueOnError)
	dir := f.String("dir", "", "absolute installation directory")
	channel := f.String("channel", "", "target channel (defaults to installed channel)")
	migrate := f.Bool("migrate", false, "explicitly migrate Classic to Native with unchanged grants")
	rollback := f.String("rollback", "", "restore exact snapshot ID printed by update")
	f.StringVar(&source.Tag, "tag", "", "exact Device release tag")
	f.StringVar(&source.Pin, "pin", "", "independent SHA256 of channels.json")
	f.StringVar(&source.Directory, "source", "", "local verified release directory instead of GitHub")
	f.StringVar(&source.Mirror, "mirror", "", "optional HTTPS mirror for the same archive")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected update arguments")
	}
	if *rollback != "" {
		if *channel != "" || *migrate || source != (devicerelease.Source{}) || !filepath.IsLocal(*rollback) || filepath.Base(*rollback) != *rollback || strings.ContainsAny(*rollback, "./\\:") {
			return errors.New("use -rollback ID with only -dir")
		}
	} else {
		if source.Tag == "" || source.Pin == "" {
			return errors.New("expected -tag and -pin, or -rollback ID")
		}
		if *migrate && *channel != "native" {
			return errors.New("migration requires -channel native")
		}
		if *channel != "" && *channel != "classic" && *channel != "native" {
			return errors.New("expected classic or native")
		}
	}
	if os.Geteuid() == 0 {
		return errors.New("run as the installed device user")
	}
	root, err := nativeCLIRoot(*dir)
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	pair := filepath.Join(root, "pair")
	managed := filepath.Join(pair, ".cloudpiercer-service")
	s := serviceSpec{Name: serviceName(pair), Pair: pair, Config: filepath.Join(root, "dc.json"), Binary: cliExecutable(managed)}
	manifest := filepath.Join(managed, "service.json")
	portable := cliExecutable(root)
	for _, p := range []string{root, managed, manifest, s.Config, s.Binary, portable} {
		if err := checkPrivatePath(p); err != nil {
			return fmt.Errorf("installation %s: %w", filepath.Base(p), err)
		}
	}
	if runtime.GOOS == "windows" {
		self, err := deviceExecutable()
		if err != nil {
			return err
		}
		if strings.EqualFold(self, portable) || strings.EqualFold(self, s.Binary) {
			return errors.New("Windows locks running executables; run update from a separately extracted release")
		}
	}
	if err := checkPrivatePair(pair); err != nil {
		return err
	}
	lock, err := lockService(pair)
	if err != nil {
		return fmt.Errorf("service update lock: %w", err)
	}
	defer lock.Close()
	b, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	var m struct{ Config string }
	if len(b) > 8192 || json.Unmarshal(b, &m) != nil || m.Config != s.Config {
		return errors.New("service configuration differs from installation")
	}
	raw, err := os.ReadFile(s.Config)
	if err != nil {
		return err
	}
	var current dc.Config
	if len(raw) > 1<<20 || json.Unmarshal(raw, &current) != nil {
		return errors.New("invalid installed grant")
	}
	if *channel == "" {
		*channel = channelOf(current)
	}
	stage := filepath.Join(managed, "stage-"+rand.Text())
	err = createPrivateDir(stage)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	names := []string{filepath.Base(portable), "service" + filepath.Ext(portable), "dc.json"}
	live := []string{portable, s.Binary, s.Config}
	next := make([]string, len(names))
	for i, n := range names {
		next[i] = filepath.Join(stage, n)
	}
	var revision string
	if *rollback != "" {
		saved := filepath.Join(managed, "snapshot-"+*rollback)
		if err := restoreSnapshot(saved, names, next); err != nil {
			return err
		}
		data, err := os.ReadFile(next[2])
		if err != nil {
			return err
		}
		var old dc.Config
		if json.Unmarshal(data, &old) != nil || !sameGrant(current, old) {
			return errors.New("grant differs from snapshot; refusing to overwrite current permissions")
		}
		*channel = channelOf(old)
	} else {
		cfg, err := targetConfig(raw, *channel, *migrate)
		if err != nil {
			return err
		}
		exe, c, err := source.Fetch(ctx, *channel, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return err
		}
		revision = c.Revision
		fmt.Printf("Target %s %s revision=%s minimumServer=%s\n", *channel, c.Tag, revision, c.MinimumServer)
		if err := os.WriteFile(next[0], exe, 0700); err != nil {
			return err
		}
		if err := copyExecutable(next[0], next[1]); err != nil {
			return err
		}
		if err := writeServiceFile(next[2], cfg); err != nil {
			return err
		}
	}
	// Validate the actual old and incoming binaries against the same pairing.
	if *rollback == "" {
		if err := checkUpdateBinary(ctx, s.Binary, s.Config, pair, channelOf(current), ""); err != nil {
			return fmt.Errorf("current service: %w", err)
		}
	}
	if err := checkUpdateBinary(ctx, next[1], next[2], pair, *channel, revision); err != nil {
		return fmt.Errorf("candidate: %w", err)
	}
	if *rollback == "" {
		if err := nativeService(ctx, "check-running", s); err != nil {
			return fmt.Errorf("start the installed service before updating: %w", err)
		}
		if err := requireDeviceStopped(pair); !errors.Is(err, errDeviceLockBusy) {
			return errors.New("paired service does not hold its device lock")
		}
	}
	if now, err := os.ReadFile(s.Config); err != nil || !bytes.Equal(now, raw) {
		return errors.New("grant changed during update")
	}
	id := rand.Text()
	snapshot := filepath.Join(managed, "snapshot-"+id)
	if err := createPrivateDir(snapshot); err != nil {
		return err
	}
	files := make([]replacement, len(names))
	for i, n := range names {
		files[i] = replacement{live[i], next[i], filepath.Join(snapshot, n)}
	}
	hashes, err := snapshotHashes(live)
	if err != nil {
		return err
	}
	if err := writeServiceFile(filepath.Join(snapshot, "sha256"), hashes); err != nil {
		return err
	}
	fmt.Printf("Preparing recovery snapshot %s\n", id)
	if err := replaceService(ctx, s, files); err != nil {
		// Remove only empty reservations. Failed recovery may still need files here.
		entries, e := os.ReadDir(snapshot)
		if e == nil && len(entries) == 1 && entries[0].Name() == "sha256" {
			_ = os.Remove(filepath.Join(snapshot, "sha256"))
			_ = os.Remove(snapshot)
		}
		return err
	}
	fmt.Printf("Installed %s. Local service running. Restore with update -rollback %s\n", *channel, id)
	if *channel == "native" {
		fmt.Println(connectionSummary(pair))
	}
	return nil
}

func checkUpdateBinary(ctx context.Context, exe, cfg, pair, channel, revision string) error {
	out, err := nativeOutput(ctx, exe, "version")
	if err != nil {
		return err
	}
	provider := "native"
	if channel == "classic" {
		provider = "dc"
	}
	fields := strings.Fields(out)
	// Phase 1 Classic prints dc=0.3.5 without a provider field.
	legacy := revision == "" && channel == "classic" && slices.Contains(fields, "dc="+dc.Version) && !strings.Contains(out, "provider=")
	if (!legacy && !slices.Contains(fields, "provider="+provider)) || !slices.Contains(fields, "platform="+runtime.GOOS+"/"+runtime.GOARCH) {
		return errors.New("binary provider or platform mismatch")
	}
	if revision != "" && (!slices.Contains(fields, "revision="+revision) || !slices.Contains(fields, "modified=false")) {
		return errors.New("binary source mismatch")
	}
	_, err = nativeOutput(ctx, exe, "device-check", "-dc-config", cfg, "-paired-dir", pair)
	return err
}

func snapshotHashes(paths []string) ([]byte, error) {
	var b bytes.Buffer
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "%x\n", sha256.Sum256(data))
	}
	return b.Bytes(), nil
}

func restoreSnapshot(saved string, names, next []string) error {
	if err := checkPrivatePath(saved); err != nil {
		return err
	}
	hashes, err := os.ReadFile(filepath.Join(saved, "sha256"))
	if err != nil {
		return err
	}
	for i, n := range names {
		path := filepath.Join(saved, n)
		if err := checkPrivatePath(path); err != nil {
			return err
		}
		if err := copyExecutable(path, next[i]); err != nil {
			return err
		}
	}
	if err := os.Chmod(next[2], 0600); err != nil {
		return err
	}
	got, err := snapshotHashes(next)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, hashes) {
		return errors.New("snapshot checksum mismatch")
	}
	return nil
}
