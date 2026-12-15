# Cloudpiercer Device — standalone beta candidate (REL-023)

This is a private verification candidate, not an authorized public release or
production replacement. Verify the adjacent SHA-256 and REVISION before use.
The archive contains one Go executable, this guide and license notices. It
requires no Node.js, npm, installed Desktop Commander or external ripgrep.
The bundled ripgrep is extracted into the private search state as needed.
Shells and commands invoked by agents are the device user's OS tools.

Extract outside the granted workspace. Run as the intended device user, not
root. On Unix preserve executable permission; on Windows use cloudpiercer.exe.

    cloudpiercer version
    cloudpiercer device-setup -dir /absolute/new/private/install

The version output must say provider=native. Setup uses the existing HTTPS
pairing and native user-service flow. Choose an existing workspace outside
the installation directory and explicitly decide whether to grant host
execution. The file/search catalog has 12 tools; host execution adds the six
REL-014 core process tools (18 total). No additional access is inferred.
Shell/process access uses the OS user's permissions, not a filesystem sandbox.

The existing lifecycle commands remain available from the portable binary:

    cloudpiercer device-check -dc-config /absolute/install/dc.json -paired-dir /absolute/install/pair
    cloudpiercer device-service status -paired-dir /absolute/install/pair
    cloudpiercer device-service stop -paired-dir /absolute/install/pair
    cloudpiercer device-service start -paired-dir /absolute/install/pair
    cloudpiercer device-service update -paired-dir /absolute/install/pair
    cloudpiercer device-service uninstall -paired-dir /absolute/install/pair

Use a newly extracted, verified candidate for update and the portable
binary for uninstall. The existing executable swap preserves the pairing
identity and grant; uninstall removes the registered service, not credentials.
Verify actual online state and authorized MCP calls; process start is not
an end-to-end check.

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
