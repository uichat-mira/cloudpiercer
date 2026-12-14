package dc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Exact npm 0.3.5 dist/index.js bytes; not a general source rewriter.
// The MIT upstream package remains installed, with one explicit local patch.
const upstreamEntrySHA = "7e58b9d5d64732ff8cd77cd477de30751feb6b59bc2353dfaa78825f015b2f2b"
const preparedEntrySHA = "4544bd2eaf1d35f69e3b53dff2a7bcc7be04b9562d56aabc0734614159de5a29"
const eagerBrowser = "            ensureChromeAvailable();"
const noPrewarm = "            // Cloudpiercer: PDF browser is not prewarmed."

func installedEntry(path string) (string, error) {
	entry, err := canonical(path, false)
	if err != nil {
		return "", fmt.Errorf("DC entry: %w", err)
	}
	if filepath.Base(entry) != "index.js" || filepath.Base(filepath.Dir(entry)) != "dist" {
		return "", errors.New("DC entry must be installed dist/index.js")
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(entry)), "package.json"))
	if err != nil {
		return "", err
	}
	var pkg struct{ Name, Version string }
	if json.Unmarshal(b, &pkg) != nil || pkg.Name != "@wonderwhy-er/desktop-commander" || pkg.Version != Version {
		return "", fmt.Errorf("install @wonderwhy-er/desktop-commander@%s", Version)
	}
	return entry, nil
}

func entryDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PrepareEntry must be called by an operator on a dedicated, stopped provider
// installation. It never modifies other files or accepts unknown upstream bytes.
func PrepareEntry(path string) error {
	entry, err := installedEntry(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(entry)
	if err != nil {
		return err
	}
	switch entryDigest(data) {
	case preparedEntrySHA:
		return nil
	case upstreamEntrySHA:
	default:
		return errors.New("unsupported DC entry contents; reinstall the pinned npm package")
	}
	if bytes.Count(data, []byte(eagerBrowser)) != 1 {
		return errors.New("unexpected DC startup hook")
	}
	data = bytes.Replace(data, []byte(eagerBrowser), []byte(noPrewarm), 1)
	if entryDigest(data) != preparedEntrySHA {
		return errors.New("unexpected prepared DC entry")
	}
	info, err := os.Stat(entry)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(entry), ".cloudpiercer-entry-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(info.Mode().Perm()); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), entry)
}

// Command is the only DC subprocess startup path. Never silently download
// Chrome for a PDF-generation tool we do not grant, or modify an installation.
func Command(ctx context.Context, node, path, home, cwd, executionPath string) (*exec.Cmd, error) {
	entry, err := installedEntry(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(entry)
	if err != nil {
		return nil, err
	}
	if entryDigest(data) != preparedEntrySHA {
		return nil, errors.New("DC entry is not prepared; run cloudpiercer prepare-dc on the dedicated stopped provider installation")
	}
	cmd := exec.CommandContext(ctx, node, entry, "--no-onboarding")
	cmd.Dir = cwd
	cmd.Env = providerEnv(home, executionPath)
	cmd.Stderr = os.Stderr
	return cmd, nil
}
