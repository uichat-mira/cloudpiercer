# Device candidate delivery — REL-012-B

First slice: portable native build candidates for macOS (Apple Silicon and
Intel), Linux (amd64 and arm64), and Windows (amd64). These are not installers
or a stable release yet. Windows ARM64 and mobile are outside this build
matrix. No Docker is needed on a device. Each archive includes the Go
executable, license, this guide and source revision; the adjacent SHA256
file verifies the archive. The executable retains independent Server mode.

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

This starts a foreground device only. Do not launch a second instance against
an already running pairing. Keep credentials outside granted writable
directories. On Windows use a private user-profile folder with appropriate
ACLs; POSIX modes alone do not establish Windows ACL privacy.

Native service registration, Windows ACL enforcement, lifecycle commands,
updates and per-platform installation/reboot tests remain REL-012-B work.
Cross-build success alone proves neither installation nor native DC runtime.
