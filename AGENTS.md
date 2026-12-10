# Cloudpiercer

Follow the current organization AGENTS.md. Preserve a small Go core and standard MCP boundaries. Device/account identity in Mira-hosted mode belongs to Mira ID; independent deployments supply their own trusted identities.

## Start here

Read [the accepted HTTPS vertical slice and recovery runbook](docs/hosted-vertical.md) before changing transport, deployment, authentication or provider boundaries. It records observed results and lessons from the public single-device pilot on 2026-12-10. Older private and raw WAN trial documents describe historical experiments, not the current deployment instructions.

## Verification and release

Use go vet ./..., go test -race ./..., and CGO_ENABLED=0 go build ./cmd/cloudpiercer for fast checks. The opt-in DC vertical test is documented in docs/mcp-vertical.md; it requires the pinned local provider, and default tests do not prove DC interoperability.

Feature branches are CI-only; dev/test/prod follow the organization environment model. The public pilot uses the production workflow on prod, the existing HTTPS ingress, loopback Go listeners, a pinned device credential and a narrow fixture grant. Do not weaken host-key, public Host, peer TLS or authorization checks. Preserve existing unrelated services. A successful deployment or HTTP 401 is not MCP tool acceptance; run authenticated tool discovery and a real invocation. Do not treat the accepted single-device pilot as generally available or as Mira ID integration. A general hosted release requires verified identity/access boundaries, credential lifecycle, deployment/rollback and real E2E evidence. Do not expose credentials or unrestricted local execution to make a test pass.

When DC is unavailable, continue source/CI work through GitHub and use observable public behavior for diagnosis. Explicitly record runtime evidence gaps rather than inventing a machine observation.
