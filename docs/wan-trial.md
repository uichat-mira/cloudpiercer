# Temporary native WAN trial

This is an isolated, manually started test, not a hosted production service or Mira ID replacement. The user explicitly requested a public Internet end-to-end experiment. The normal CLI still requires numeric loopback endpoints.

An explicit -wan-trial flag on server/device permits a 15-minute experiment. The reverse transport always requires TLS 1.3 verified on both peers. The WAN MCP listener is HTTPS with mandatory TLS client verification and the existing bearer check. The smoke client requires verified HTTPS for non-loopback, accepts explicit CA/client certificate/key, disables proxying and redirects, and sends the token only to that endpoint. Use a fresh dedicated CA, distinct device and consumer client certificates, and a server certificate with the expected IP/DNS SAN. Do not export the CA signing key or device private key. The only locally granted tool remains read_file for the exact disposable fixture.

Use the personal node, a non-root account, unused ports and disposable files. No DNS, existing production services, firewall, or systemd changes are authorized by this trial. Do not expose general file access or shell execution. Stop both trial processes and remove credentials/artifacts after testing. Do not interpret a loopback test as Internet reachability or a trial as a production release.

Evidence 2026-12-10: Mac independent processes with WAN mode on loopback, real DC 0.3.5, P-256 trial certificates: HTTPS tool discovery/call passed, missing client cert rejected, valid cert without bearer returned 401, wrong path rejected; Go race/vet passed and Linux AMD64 binary built. Cross-host Internet evidence pending.
