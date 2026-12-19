# REL-052 · macOS signing identity experiment

[Issue #46](https://github.com/uichat-mira/cloudpiercer/issues/46) · tested on macOS 26.6 (25G72), arm64, Go 1.27.5, from 671957c.

The client does not link this package. It contains only Darwin tests.
The harness builds inert Go fixtures and never launches them. It uses a
private test keychain per fixture with a random password passed over stdin,
disables keychain UI in the child, and deletes the keychain on cleanup.
It does not configure trust, run a LaunchAgent or request folder access.
Run from a disposable macOS user session with Go available.

## Reproduce

From the repository root, run the two commands separately.

```sh
CGO_ENABLED=0 REL052_TEST=1 go test -count=2 -v -run '^TestMacIdentity$' ./internal/macosidentity
CGO_ENABLED=0 REL052_TEST=1 REL052_REBUILD=1 go test -count=1 -v -run '^TestMacIdentity$' ./internal/macosidentity
```

The first command passed twice. Concurrent initialization, separate signing
processes, a locked keychain with the wrong password, missing certificate
or keychain, and a different signing identity are covered. The two Go
payloads have distinct CDHashes. The second satisfies the first app's
designated requirement. The independently signed control fails that check.

The second command **fails** when the signer itself is rebuilt and replaced
at the same path. It reports OSStatus -2070 (errSecInternalComponent).
The matching securityd ACL rejection identified a cdhash requirement on
the imported private key for the original signer. The rebuilt signer
succeeds with a fresh keychain. Restoring the original signer allows
another build to satisfy the original requirement. Keep the failing
assertion until a candidate can meet the upgrade contract.

## Decision boundary

On this Mac, security find-identity listed the temporary self-signed
identity as untrusted. The codesign CLI could not select it by name or
certificate hash. This experiment uses private SecCodeSigner SPI through
purego and legacy keychain APIs. Missing symbols fail the probe. The ABI
and behavior on other OS versions are unverified.

The test driver retains the unlock secret only in memory. It does not
solve storage across logins, long-term certificate renewal, or authorization
of an updated signer. Do not ship the SPI, broaden private key access,
replace lost identities silently or treat this test as TCC acceptance.
The default test suite skips the opt-in probes.
