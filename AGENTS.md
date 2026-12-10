# Cloudpiercer

Follow the current organization AGENTS.md. Preserve a small Go core and standard MCP boundaries. Device/account identity in Mira-hosted mode belongs to Mira ID; independent deployments supply their own trusted identities.

## Verification and release

Use go vet ./..., go test -race ./..., and CGO_ENABLED=0 go build ./cmd/cloudpiercer for fast checks. The opt-in DC vertical test is documented in docs/mcp-vertical.md; it requires the pinned local provider, and default tests do not prove DC interoperability.

Feature branches are CI-only; dev/test/prod follow the organization environment model. The existing CLI is a single-device, loopback-only trial. CI builds the Linux AMD64 artifact. The manual personal-node preflight consumes organization deployment secrets in the production environment and checks the previously verified personal host fingerprint before any operation; it does not deploy. A production release requires a separately verified hosted identity/access boundary, a deployment and rollback contract, and actual remote E2E evidence. Never deploy the trial as a public service or weaken host-key validation, open ports, or alter unrelated services.
