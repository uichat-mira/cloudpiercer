# Cloudpiercer Device — Native Beta

This is a Native Beta pre-release. Verify the adjacent SHA-256 and REVISION before use.
The archive contains one Go executable, this guide and license notices. It
requires no Node.js, npm, installed Desktop Commander or external ripgrep.
The bundled ripgrep is extracted into the private search state as needed.
Shells and commands invoked by agents are the device user's OS tools.

Extract outside the granted workspace. Run as the intended device user, not
root. On Unix preserve executable permission; on Windows use cloudpiercer.exe.

Run `cloudpiercer` without arguments in an interactive terminal for the Chinese device menu.
Use ↑/↓ and Enter to run one action, r to refresh, or q/Esc to exit.
The menu reads the default installation. Unavailable service metrics show as —.
Redirected input or output still prints help. Explicit commands keep their usual flags.

From the verified extracted executable on macOS/Linux:

    ./cloudpiercer version
    ./cloudpiercer login

On Termux (Android ARM64), choose the Android archive. Run
\`./cloudpiercer login -foreground\` for a terminal session. Leave the session
open and press Ctrl+C to disconnect. The web installer offers this as
option 1. It reuses an existing pairing and grant, including rc.11 installs
where service setup failed. It runs the verified download for the session
and does not replace an older installed executable. Repeat the installer
for another session on those devices. A fresh install can reconnect using
\`cloudpiercer foreground\`. A running device holds the same exclusive lock
in both modes. Confirm the connection on the Devices page.

For a managed service, install \`termux-services\`, open a new Termux shell,
and run \`./cloudpiercer login\` (web option 2). If Android denies launching
\`sv\`, use the foreground option. If the default shell itself cannot be
executed due to permissions, the Android terminal tool can start the OS
shell instead and reports the actual shell. Explicit shell choices are kept.

After confirmation, a new Native install creates or reuses `$HOME/workspace`
as its file grant and working directory. To select another existing directory,
use `./cloudpiercer login -workspace /absolute/path` on first install.
The default installation links `$PREFIX/bin/cloudpiercer` to the installed
CLI. Run `cloudpiercer status` in the same shell. Existing commands are never
overwritten. To restore a missing link for an already paired installation,
run `./cloudpiercer login` from the extracted new Android archive.
The Android executable uses the Android system DNS resolver via NDK/cgo; no
PRoot or custom DNS server is needed. Android may stop background apps;
Termux:Boot and OS battery settings are separate from the user service.

On Windows, sign in to the desktop as the intended user and run `.\cloudpiercer.exe login`.
The scheduled task uses that user's interactive session. A secondary
logon alone can register the task but cannot start it. If status reports
267011 (task has never run), sign in as that user and run
`.\cloudpiercer.exe start`, then `.\cloudpiercer.exe login` to register PATH.
Version output must say provider=native. Login reuses the existing HTTPS
pairing and native user-service flow. Choose a workspace outside the
installation directory and explicitly decide whether to grant host
execution. The file/search catalog has 12 tools; host execution adds six
REL-014 core process tools (18 total). No additional access is inferred.
Shell/process access uses the OS user's permissions, not a filesystem sandbox.

Login installs the portable CLI under the user's configuration directory
in `Cloudpiercer`. Outside Termux, it registers that directory on the user's
PATH (supported Unix login shells or Windows user environment). Open a new
terminal on those platforms before running these commands.

    cloudpiercer status
    cloudpiercer stop
    cloudpiercer start
    cloudpiercer restart
    cloudpiercer version
    cloudpiercer help
    cloudpiercer uninstall

Status reports local scheduler state separately from the last authenticated
control connection/heartbeat. Expired or absent observations are unknown;
a running local process is not an online device or an authorized MCP call.
Uninstall removes the managed service and retains the portable CLI, identity
and grant for recovery; revoke server-side access separately in the web console.
Login on an already-paired installation never creates a new identity. It
can reinstall a removed service with the existing pair. If the default
directory holds Classic, the Native CLI reports the conflict and does not
overwrite it. For an explicit alternative private directory, run the extracted
CLI with `login -dir ABSOLUTE_PATH` and use that directory's executable and
`-dir ABSOLUTE_PATH` in later lifecycle commands; it is not added to PATH
automatically. Unknown shell or a conflicting executable on PATH is reported
with manual recovery instructions.

## Explicit release update and recovery

Use an extracted REL-040 or later updater. Windows requires a separate
executable outside the installation. Keep this updater for recovery even
after restoring a version without the update command. Use the intended OS
user and the same absolute -dir for custom installs.

    cloudpiercer update -tag TAG -pin SHA256
    cloudpiercer update -tag TAG -pin SHA256 -source /absolute/release
    cloudpiercer update -tag TAG -pin SHA256 -channel native -migrate
    cloudpiercer update -rollback SNAPSHOT_ID

TAG names one Device release. SHA256 pins its canonical GitHub channels.json
from an independently verified source. The offline directory must contain
that file and the selected ZIP. An optional -mirror HTTPS_BASE can retry
transport failures for that exact ZIP. Check the minimum Server revision
against deployment records. The client cannot infer Server compatibility
from commit ordering.

Update starts from a running service. It preserves the installed channel by
default. Classic to Native requires explicit migration and an unchanged grant.
Unsupported tools block migration. Keep the original Node and DC installation
available to restore Classic. New Native installations have no Classic
snapshot. Changing directory, tool or host permissions invalidates rollback
to snapshots with different grants.

Save the printed snapshot ID. The CLI, service executable and dc.json are
retained under pair/.cloudpiercer-service/snapshot-ID until service removal.
Snapshots consume disk space. Credentials stay in the original pair directory.
The low-level device-service update command only replaces the service binary.
A swap or startup error triggers recovery of the previous files and local
service. If recovery reports failure, preserve the snapshot and logs. A power
loss mid-swap may require manual repair. Check status and an authorized MCP
tool call before relying on the new installation. Local start alone does
not verify remote connectivity. No public release is implied.

## macOS file access

The LaunchAgent runs the executable inside `穿云 Cloudpiercer.app` in the
private service directory. Default installations also link it into
`~/Applications` when the name is available. Double-click the app for
permission guidance or to reveal the bundle. Use the CLI to manage the service.
If you upgraded with a pre-bundle CLI, run `cloudpiercer restart` with the
new CLI to migrate the standard LaunchAgent. For a custom installation,
include `-dir /absolute/install/path` and open the bundle under
`pair/.cloudpiercer-service` directly.

macOS controls access separately from account grants. After requesting
access to a protected folder, check System Settings → Privacy & Security →
Files and Folders for the requesting app. Enable only the folders you need.
Restart the service and retry the operation. Packaging does not grant access.
The bundle uses a local ad hoc signature. macOS may request permission
again after an update. The original executable retains its release checksum.
