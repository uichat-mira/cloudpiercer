package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/dc"
)

func TestPrivatePairDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := createPrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := checkPrivatePath(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "private.key")
	if err := os.WriteFile(path, []byte("disposable test marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkPrivatePath(path); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if err := checkPrivatePath(path); err == nil {
			t.Fatal("public file accepted")
		}
	}
}

func TestPairedDeviceLock(t *testing.T) {
	dir := t.TempDir()
	lock, err := lockPairedDevice(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lockPairedDevice(dir); !errors.Is(err, errDeviceLockBusy) {
		if second != nil {
			second.Close()
		}
		lock.Close()
		t.Fatalf("duplicate lock: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	lock, err = lockPairedDevice(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}

// Opt-in native scheduler exercise. The device can only dial an unavailable
// loopback port; no production account, identity, or remote grant is created.
// The real pinned DC is prepared separately by the operator.
func TestNativeServiceLifecycle(t *testing.T) {
	testNativeService(t, false)
}

// A secondary logon loads HKCU but does not provide a desktop token to Task
// Scheduler. The real console user's lifecycle is exercised separately.
func TestWindowsSecondaryLogon(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("CP_TEST_USER_PROFILE") != "1" {
		t.Skip("disposable Windows secondary account required")
	}
	testNativeService(t, true)
}

func testNativeService(t *testing.T, secondary bool) {
	if os.Getenv("CLOUDPIERCER_NATIVE_SERVICE_TEST") != "1" {
		t.Skip("opt-in native user service test")
	}
	standalone := os.Getenv("CP_NATIVE_STANDALONE") == "1"
	entry := os.Getenv("CLOUDPIERCER_DC_ENTRY")
	if !standalone && entry == "" {
		t.Fatal("prepared real DC entry required")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "private-install")
	profile := os.Getenv("CP_TEST_USER_PROFILE") == "1"
	if profile {
		if !standalone || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
			t.Fatal("requires disposable hosted profile")
		}
		root, err = defaultDeviceRoot()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(root); !os.IsNotExist(err) {
			t.Fatal("expected clean profile")
		}
	}
	if err := createPrivateDir(root); err != nil {
		t.Fatal(err)
	}
	pair := filepath.Join(root, "pair")
	if err := createPrivateDir(pair); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(pair, "credentials")
	if err := pairRequest([]string{"-id", "service-fixture", "-dir", cred}); err != nil {
		t.Fatal(err)
	}
	der, err := readPEM(filepath.Join(cred, "device.key"), "PRIVATE KEY")
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		t.Fatal(err)
	}
	signer := key.(crypto.Signer)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "service-fixture"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	certDER, err := x509.CreateCertificate(rand.Reader, cert, cert, signer.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"device.pem", "ca.pem"} {
		if err := exclusivePEM(filepath.Join(cred, name), "CERTIFICATE", certDER, 0600); err != nil {
			t.Fatal(err)
		}
	}
	meta, _ := json.Marshal(pairedMetadata{Origin: "https://127.0.0.1:1", DeviceID: "service-fixture"})
	if err := os.WriteFile(filepath.Join(cred, "pair.json"), meta, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cred, "device.csr")); err != nil {
		t.Fatal(err)
	}
	state, grant := filepath.Join(root, "state"), filepath.Join(root, "workspace")
	for _, d := range []string{state, grant} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var node string
	if !standalone {
		node, err = exec.LookPath("node")
		if err != nil {
			t.Fatal(err)
		}
		node, err = filepath.EvalSymlinks(node)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		entry = ""
	}
	cfg, _ := json.Marshal(dc.Config{Entry: entry, Node: node, StateDir: state, AllowedDirectories: []string{grant}, Tools: []string{"read_file"}})
	config := filepath.Join(root, "dc.json")
	if err := os.WriteFile(config, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "candidate")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if candidate := os.Getenv("CLOUDPIERCER_NATIVE_CANDIDATE"); candidate != "" {
		if err := copyExecutable(candidate, binary); err != nil {
			t.Fatal(err)
		}
	} else {
		args := []string{"build", "-o", binary}
		if standalone {
			args = append(args, "-tags", "cloudpiercer_native")
		}
		cmd := exec.Command("go", append(args, ".")...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %v %s", err, b)
		}
	}
	if profile {
		if err := copyExecutable(binary, cliExecutable(root)); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"node", "npm", "go", "cloudpiercer"} {
			if path, err := exec.LookPath(name); err == nil {
				t.Fatalf("unexpected %s", path)
			}
		}
	}
	ctx := context.Background()
	run := func(action string, extra ...string) error {
		t.Helper()
		if profile && action != "update" {
			if action == "install" {
				action = "login"
			}
			return nativeRun(ctx, binary, action)
		}
		if standalone && action != "install" && action != "update" {
			return nativeRun(ctx, binary, append([]string{action, "-dir", root}, extra...)...)
		}
		return nativeRun(ctx, binary, append([]string{"device-service", action, "-paired-dir", pair}, extra...)...)
	}
	attempted := false
	t.Cleanup(func() {
		if attempted {
			if t.Failed() {
				if b, err := os.ReadFile(filepath.Join(pair, ".cloudpiercer-service", "stderr.log")); err == nil {
					if len(b) > 4000 {
						b = b[len(b)-4000:]
					}
					t.Logf("fixture stderr: %s", b)
				}
			}
			if _, err := os.Stat(filepath.Join(pair, ".cloudpiercer-service")); os.IsNotExist(err) {
				return
			}
			if err := nativeRun(ctx, binary, "device-service", "uninstall", "-paired-dir", pair); err != nil {
				t.Errorf("native fixture cleanup: %v", err)
			}
		}
	})
	wait := func(active bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		stable := 0
		for time.Now().Before(deadline) {
			f, err := lockPairedDevice(pair)
			if err != nil && !errors.Is(err, errDeviceLockBusy) {
				t.Fatal(err)
			}
			locked := errors.Is(err, errDeviceLockBusy)
			if f != nil {
				f.Close()
			}
			if locked == active {
				stable++
			} else {
				stable = 0
			}
			if stable >= 4 {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("device lock did not settle to active=%t", active)
	}
	attempted = true
	if secondary {
		err := run("install", "-dc-config", config)
		if err == nil || !strings.Contains(err.Error(), "device process did not settle to running=true") {
			t.Fatalf("expected explicit startup failure outside a desktop session: %v", err)
		}
		wait(false)
		status, err := nativeOutput(ctx, binary, "status")
		if err != nil || !strings.Contains(status, "267011") || !strings.Contains(status, "Connection: not running locally") {
			t.Fatalf("expected registered but never run (SCHED_S_TASK_HAS_NOT_RUN): %s %v", status, err)
		}
		// Test PATH independently: a failed first login must not claim to have installed it.
		if err := registerUserCLIPath(root); err != nil {
			t.Fatal(err)
		}
		checkNewTerminal(t, root, "Connection: not running locally")
		if err := run("uninstall"); err != nil {
			t.Fatal(err)
		}
		attempted = false
		t.Log("SECONDARY_LOGON_OK: ordinary HKCU PATH, registered but never run, no false online status")
		return
	}
	if err := run("install", "-dc-config", config); err != nil {
		if status, diag := nativeOutput(ctx, binary, "device-service", "status", "-paired-dir", pair); diag == nil {
			t.Logf("scheduler after install failure: %s", status)
		} else {
			t.Logf("scheduler status: %v", diag)
		}
		t.Fatal(err)
	}
	wait(true)
	if err := run("status"); err != nil {
		t.Fatal(err)
	}
	if standalone {
		out, err := nativeOutput(ctx, binary, "status", "-dir", root)
		if err != nil || !strings.Contains(out, "Connection: disconnected") {
			t.Fatalf("local service is running but unavailable fixture must be disconnected: %s %v", out, err)
		}
	}
	if err := run("stop"); err != nil {
		t.Fatal(err)
	}
	wait(false)
	if err := run("start"); err != nil {
		t.Fatal(err)
	}
	wait(true)
	if standalone {
		if err := run("login", "-server", "https://127.0.0.1:1"); err != nil {
			t.Fatal(err)
		}
		if profile {
			checkNewTerminal(t, root, "Connection: disconnected")
		}
		if err := run("restart"); err != nil {
			t.Fatal(err)
		}
		wait(true)
	}
	if err := run("update"); err != nil {
		t.Fatal(err)
	}
	wait(true)
	if os.Getenv("CP_TEST_UPDATE_FAILURE") == "1" {
		managed := filepath.Join(pair, ".cloudpiercer-service")
		exe := cliExecutable(managed)
		spec := serviceSpec{Name: serviceName(pair), Pair: pair, Config: config, Binary: exe}
		before, err := snapshotHashes([]string{exe, config})
		if err != nil {
			t.Fatal(err)
		}
		// A missing staged config fails after the executable has been replaced.
		stage := filepath.Join(managed, "trial")
		if err := copyExecutable(binary, stage); err != nil {
			t.Fatal(err)
		}
		err = replaceService(ctx, spec, []replacement{{exe, stage, exe + ".old"}, {config, config + ".missing", config + ".old"}})
		if err == nil || !strings.Contains(err.Error(), "previous files restored and service running") {
			t.Fatalf("unexpected recovery: %v", err)
		}
		wait(true)
		after, err := snapshotHashes([]string{exe, config})
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("rollback did not restore original files", err)
		}
		t.Log("UPDATE_FAILURE_RESTORED")
	}
	if err := run("uninstall"); err != nil {
		t.Fatal(err)
	}
	attempted = false
	wait(false)
	actual, err := readPEM(filepath.Join(cred, "device.key"), "PRIVATE KEY")
	if err != nil || !bytes.Equal(actual, der) {
		t.Fatal("device identity changed")
	}
	if _, err := os.Stat(filepath.Join(pair, ".cloudpiercer-service")); !os.IsNotExist(err) {
		t.Fatal("managed installation was not removed")
	}
	t.Log("NATIVE_SERVICE_LIFECYCLE_OK: install/start/stop/update/uninstall; pairing key retained")
}

func checkNewTerminal(t *testing.T, root, want string) {
	t.Helper()
	// A new shell must locate the installed CLI without the bootstrap directory.
	shell, args := "/bin/bash", []string{"-ic", `set -e; test "$(command -v cloudpiercer)" = "$CP_EXPECTED"; cloudpiercer help; cloudpiercer version; cloudpiercer status`}
	if runtime.GOOS == "windows" {
		shell = "powershell.exe"
		args = []string{"-NoProfile", "-Command", `$ErrorActionPreference='Stop'
$env:Path += ';'+[Environment]::GetEnvironmentVariable('Path','User')
if ((Get-Command cloudpiercer).Source -ne $env:CP_EXPECTED) { throw 'wrong executable' }
foreach ($op in 'help','version','status') { cloudpiercer $op; if ($LASTEXITCODE) {exit $LASTEXITCODE} }`}
	}
	t.Setenv("CP_EXPECTED", cliExecutable(root))
	out, err := exec.Command(shell, args...).CombinedOutput()
	t.Logf("new terminal: %s", out)
	if err != nil || !bytes.Contains(out, []byte("provider=native")) || !bytes.Contains(out, []byte(want)) {
		t.Fatalf("terminal check failed: %v", err)
	}
}
