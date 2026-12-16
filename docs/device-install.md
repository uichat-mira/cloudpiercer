# Device candidate delivery — REL-012-B

First slice: portable native build candidates for macOS (Apple Silicon and
Intel), Linux (amd64 and arm64), and Windows (amd64). These are versioned native candidates, not a stable release yet. Windows ARM64 and mobile are outside this build
matrix. No Docker is needed on a device. Each archive includes the Go
executable, license, this guide and source revision; the adjacent SHA256
file verifies the archive. The executable retains independent Server mode.

## One-command first install (DC edition)

Requires Node.js >=22.12 with npm on PATH. If missing, install from
https://nodejs.org/ and reopen the terminal. No global npm packages or Docker
are required. Run as the intended device user, not root.

macOS/Linux (Terminal):

    curl -fsSL https://cloud-piercer.tomzlab.cn/install.sh | sh

Windows (PowerShell):

    irm https://cloud-piercer.tomzlab.cn/install.ps1 | iex

The scripts fetch the shared bootstrap, select a published Phase 1
`device-<SHA>` prerelease from GitHub Releases (optionally pin it with
`CLOUDPIERCER_DEVICE_TAG`), download the matching platform ZIP and SHA-256,
verify the checksum and embedded revision, then invoke `device-setup`.
No matching public candidate means an explicit error, not an unverified
download or a different Provider. The first install requires a candidate
that includes `device-setup`; this is not a claim that one has been published.

Setup asks for the HTTPS server origin (official by default; self-hosted is
supported), one existing absolute workspace and explicit host execution
permission. It installs the pinned DC package in a dedicated local directory,
retains the generated npm lockfile, prepares the entry, verifies the grant,
pairs using the existing short-code flow and registers the existing native
user service. The 12 file/search tools are the default; selecting all 24
non-reporting tools grants host execution and shared configuration/history
access with the OS user's permissions. Never treat this as a directory sandbox.

The private installation defaults to the user's OS config directory /
Cloudpiercer. An existing path is not overwritten or re-paired. The portable
binary is retained for lifecycle commands; if an error occurs, the installer
prints the installation path and recovery command after pairing. Inspect
device/account state before retrying uncertain pairing. Native service start
does not prove online status or MCP readiness. Use the device page and
a real authorized tool invocation to confirm. For a pre-existing installation,
use the existing update procedure below.

## Public delivery (separate release authority)

CI Artifacts expire and require a GitHub account; they are not a public
distribution channel. The manually dispatched **Publish Device candidate**
workflow (on prod only) prepares all five packages from a successful dev
push at exactly the selected prod revision, verifies the Mira Gate, SHA256
and embedded REVISION, and publishes them as versioned GitHub Release
assets. It does not deploy Server or move prod. Candidate publication
requires separate maintainer authorization; a successful CI or deployment
does not authorize it. The public Releases index is the stable place to
find published candidates. Do not advertise any specific release asset
before it exists and its anonymous download is verified.

An operator can prepare the same exact assets locally without publishing:

    python3 scripts/prepare-device-release.py uichat-mira/cloudpiercer FULL_SHA /absolute/new/output-directory

This requires GitHub CLI access to the successful CI run and all five
unexpired artifacts. It never creates a tag or release.

Use Node >=22.12 and a dedicated installed
@wonderwhy-er/desktop-commander@0.3.5 package with its npm lockfile.
Use a stable absolute Node executable path rather than an ephemeral shell
version-manager directory. Follow repository docs/managed-dc.md for existing
local grant and provider preparation instructions. Do not run as root.

Extract to a user-owned location. On Unix use chmod +x cloudpiercer if the
extractor loses executable mode. On Windows run cloudpiercer.exe.

    cloudpiercer version

Prepare the dedicated stopped provider with prepare-dc, then create an
explicit local dc.json grant according to docs/managed-dc.md. Do not infer
broad directory or shell access.

    cloudpiercer device-check -dc-config /absolute/path/dc.json

The check uses the actual runtime grant validation, Node version probe
and pinned prepared-entry hash. It does not start DC or pair a device.
A successful check does not establish network or tool availability.

Use the existing short-code flow with an HTTPS origin and a new absolute
private directory, then check the paired credentials and start:

    cloudpiercer pair -url https://your-server.example -dir /absolute/private/pair
    cloudpiercer device-check -dc-config /absolute/path/dc.json -paired-dir /absolute/private/pair
    cloudpiercer device -dc-config /absolute/path/dc.json -paired-dir /absolute/private/pair

The last command starts a foreground device. Stop it before registering the
native service; the paired-directory OS lock refuses another instance.

## User-level installation and lifecycle

Use an extracted, checksum-verified candidate and a prepared, existing
pairing directory. The local DC config must explicitly specify a stable
absolute Node executable. The managed executable is copied to the private
pairing directory's .cloudpiercer-service subdirectory. No root/elevation,
Docker, custom supervisor or additional runtime is required.

    cloudpiercer device-service install -paired-dir /absolute/private/pair -dc-config /absolute/path/dc.json
    cloudpiercer device-service status -paired-dir /absolute/private/pair
    cloudpiercer device-service stop -paired-dir /absolute/private/pair
    cloudpiercer device-service start -paired-dir /absolute/private/pair

macOS uses a LaunchAgent in the logged-in user's GUI session, Linux a
systemd --user unit in an available user manager, and Windows a Task
Scheduler interactive-token logon task at least privilege. Stop disables
automatic startup; start enables it. Default recovery is on user login,
not before login. Linux linger is not enabled automatically; on a
headless account without a user manager, installation fails explicitly.

New pairing directories on Windows have an explicit protected inheritable
ACL for the current user, SYSTEM and Administrators before private keys
are written. Installation inspects the actual ACLs; old insecure pairing
directories are refused rather than silently modifying their contents.
Unix pairing directories and files must remain private. Keep the entire
pairing directory, executable and config outside any granted workspace.

## Upgrade and remove

Extract and verify a newer candidate separately. Run its executable (not
the installed copy):

    cloudpiercer device-service update -paired-dir /absolute/private/pair

The command preflights the new runtime, stops the native service, swaps
only the managed executable, starts the service and retains a timestamped
previous executable. A failed native start attempts to restore the
previous binary. Native start acceptance does not prove provider readiness
or a connected device; check the actual MCP connection. If the new runtime
starts but fails after registration, invoke update from the retained
previous executable after copying it outside the managed directory. No
pairing, credentials, local grant or npm package is recreated on update.

    cloudpiercer device-service uninstall -paired-dir /absolute/private/pair

Use the portable executable for uninstall. This unregisters the native
service and removes only the managed executable directory (including
retained binaries); the original pairing credentials and local provider
configuration remain. Revoke the device through its owning account when
retiring it; uninstall is not server-side revocation.

If an OS registration fails partway, keep the diagnostic error and inspect
the native manager before retrying. Never delete pairing credentials to
repair an installation. Native status is OS process state, not remote tool
availability. The opt-in TestNativeServiceLifecycle uses real DC with a
disposable loopback-only pairing and tests install, stop, start, update,
uninstall and key preservation. Production pairing, real MCP call and
reboot/login recovery require separate evidence on each target OS.

## Native verification record — 2026-12-14

- macOS arm64, physical Mac: the disposable native lifecycle fixture passed
  against f5ed340 (install, stop, start, binary replacement, uninstall,
  private key preserved). The real DC provider also passed the owned MID,
  delegated OAuth and credential rotation/revocation integration fixtures.
- Linux amd64, GitHub-hosted Ubuntu: the native systemd user manager and
  the same actual lifecycle fixture passed on
  https://github.com/uichat-mira/cloudpiercer/actions/runs/49161460112 .
  Linger was enabled only on the disposable runner. The actual DC/MID/OAuth
  integration fixtures passed as well.
- Windows amd64, physical PC: the exact checksum-verified 926bfaf candidate
  from https://github.com/uichat-mira/cloudpiercer/actions/runs/49161812053
  passed private ACL, single-instance lock and Task Scheduler lifecycle
  (52.69 seconds for install, stop, start, update and uninstall). The key
  was unchanged and the managed installation removed. The initial XML
  import failure was fixed by using the native ScheduledTasks string XML
  interface; no administrator elevation or production pairing was added.

The native lifecycle fixture intentionally uses an unavailable loopback
endpoint. Provider/MCP integration fixtures exercise the actual provider and
protocol separately with test identities. Neither is evidence of a new live
Mira ID account approval, a real user login after host reboot, or a fresh
production authorization. Those are still acceptance gaps, not a reason to
modify existing devices, restart a work machine, or alter the production
server user's login policy.


## Dual-channel candidate updates (REL-040)

Use a separately extracted REL-040 or later executable with
`cloudpiercer update -tag TAG -pin SHA256` to update Classic in place.
Use the independent checksum of the canonical channels.json. Add
`-source DIRECTORY` for offline assets. Explicit `-channel native -migrate`
requires an unchanged, supported grant. Keep DC and Node for recovery.
Use the same updater with `update -rollback SNAPSHOT_ID` to restore the
saved CLI, service and configuration. Include `-dir ABSOLUTE_PATH` for
custom installations. See the Native guide for limitations.
