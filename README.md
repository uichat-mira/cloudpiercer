# Cloudpiercer · 穿云

Lightweight, high-performance, focused, powerful, self-hosted remote computer operation infrastructure for any agent.

[Phase 1 product decisions](docs/PRODUCT.md) · Go + Mira ID + Desktop Commander + standard MCP.

## Current milestone

The public HTTPS/WSS single-device vertical slice has been demonstrated with a real Desktop Commander provider. See [accepted evidence, engineering lessons and recovery runbook](docs/hosted-vertical.md). This proves feasibility, not general hosted service readiness.

## Brand assets

[Cloudpiercer identity and application icons](docs/branding/cloudpiercer/README.md).

## Engineering workflow

Two long-lived branches: `dev` for development and CI; `prod` automatically verifies and deploys to the cloud. See [AGENTS.md](AGENTS.md) for the repository-specific environment exception.

## Identity and deployment boundary

Mira-operated instances integrate Mira ID; independent self-hosted instances remain independent of Mira-operated cloud services. The canonical product and authorization boundaries are defined in [PRODUCT.md](docs/PRODUCT.md). The currently deployed single-device pilot is not the full product or a Mira ID hosted release.
