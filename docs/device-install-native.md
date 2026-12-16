# Cloudpiercer Device — Native CLI beta candidate (REL-038)

This is a private verification candidate, not an authorized public release or
production replacement. Verify the adjacent SHA-256 and REVISION before use.
The archive contains one Go executable, this guide and license notices. It
requires no Node.js, npm, installed Desktop Commander or external ripgrep.
The bundled ripgrep is extracted into the private search state as needed.
Shells and commands invoked by agents are the device user's OS tools.

Extract outside the granted workspace. Run as the intended device user, not
root. On Unix preserve executable permission; on Windows use cloudpiercer.exe.

From the verified extracted executable on macOS/Linux:

    ./cloudpiercer version
    ./cloudpiercer login

On Windows use `.\cloudpiercer.exe login`.
Version output must say provider=native. Login reuses the existing HTTPS
pairing and native user-service flow. Choose a workspace outside the
installation directory and explicitly decide whether to grant host
execution. The file/search catalog has 12 tools; host execution adds six
REL-014 core process tools (18 total). No additional access is inferred.
Shell/process access uses the OS user's permissions, not a filesystem sandbox.

Login installs the portable CLI in the existing user configuration directory
`Cloudpiercer` and registers that directory on the user's PATH (supported
Unix login shells or Windows user environment). Open a new terminal:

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

Release-based `cloudpiercer update` is not available yet (REL-039/040);
it returns an explicit error, never a successful no-op. For low-level
diagnosis and candidate recovery, the existing commands remain available:

    cloudpiercer device-check -dc-config /absolute/install/dc.json -paired-dir /absolute/install/pair
    cloudpiercer device-service status -paired-dir /absolute/install/pair
    cloudpiercer device-service update -paired-dir /absolute/install/pair

Run low-level update from the newly extracted, verified candidate. It changes
the managed service binary, not the portable CLI on PATH; coordinated
release-based update and rollback of both are REL-040 work.

For an existing DC installation, preserve its provider files, configuration,
pairing directory and known-good original executable. Native candidates
reject unsupported legacy grants rather than silently removing tools. No
production migration is authorized here. Rolling back a fresh standalone
installation to phase one would require the legacy provider and a compatible
explicit grant; that migration/rollback must be verified before replacement
qualification. Do not overwrite an existing installation or pair again to
work around an error.

The public one-command bootstrap remains phase one; beta packages are
private CI/local artifacts. No public tag or production promotion is implied.
