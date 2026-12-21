# Cloudpiercer

Follow the current organization AGENTS.md. Preserve a small Go core and standard MCP boundaries. Device/account identity in Mira-hosted mode belongs to Mira ID; independent deployments supply their own trusted identities.

## Start here

Read [the frozen Phase 1 product decisions](docs/PRODUCT.md) first; this is the canonical product scope, technical division of responsibilities and reuse policy. Read [the accepted HTTPS vertical slice and recovery runbook](docs/hosted-vertical.md) before changing transport, deployment, authentication or provider boundaries. It records observed results and lessons from the public single-device pilot on 2026-12-10. Older private and raw WAN trial documents describe historical experiments, not the current deployment instructions.

## Verification and release

Use go vet ./..., go test -race ./..., and CGO_ENABLED=0 go build ./cmd/cloudpiercer for fast checks. The opt-in DC vertical test is documented in docs/mcp-vertical.md; it requires the pinned local provider, and default tests do not prove DC interoperability.

### Repository-specific environment exception

Maintainer decision 2026-12-10: Cloudpiercer has exactly two long-lived branches, `dev` (default, development and CI) and `prod` (production). Work directly on dev; no mandatory feature branch or separate test branch. The official service and community instance share one development line and one server image. Dev CI runs formatting, module verification, vet, race tests and a Linux build in place of the omitted stages. Promote the verified dev revision to prod without unrelated changes. Every prod push automatically runs the production workflow, which repeats the checks before deployment and verifies ingress after deployment. No separate preflight or manual release approval is needed after the maintainer authorizes promotion. Only prod automatically deploys. Maintainer decision 2026-12-21 permits manual community acceptance of the current successful dev push on the Tencent instance via deploy-ce.yml. The official workflow accepts prod only. Both workflows consume the same CI digest for a revision and use independent credentials, locks, health checks and rollback. Keep pinned host checks, backups and runtime evidence. See docs/community.md.

The public pilot uses the production workflow on prod, the existing HTTPS ingress, loopback Go listeners, a pinned device credential and a narrow fixture grant. Do not weaken host-key, public Host, peer TLS or authorization checks. Preserve existing unrelated services. A successful deployment or HTTP 401 is not MCP tool acceptance; run authenticated tool discovery and a real invocation. Do not treat the accepted single-device pilot as generally available or as Mira ID integration. A general hosted release requires verified identity/access boundaries, credential lifecycle, deployment/rollback and real E2E evidence. Do not expose credentials or unrestricted local execution to make a test pass.

When DC is unavailable, continue source/CI work through GitHub and use observable public behavior for diagnosis. Explicitly record runtime evidence gaps rather than inventing a machine observation.
