# Cloudpiercer · 穿云

Lightweight, high-performance, focused, powerful, self-hosted remote computer operation infrastructure for any agent.

[Phase 1 product decisions](docs/PRODUCT.md) · Go + Mira ID + Desktop Commander + standard MCP.

## Current milestone

The standalone public HTTPS/WSS instance has demonstrated actual DC calls on Mac, Windows and Android, including browser-approved pairing on Windows and Android. See [pairing evidence and remaining acceptance](docs/mid-integration.md) and the [original pilot recovery runbook](docs/hosted-vertical.md). This does not establish general hosted service readiness.

## Device channels

Classic remains the default. Native Beta is an explicit Go client candidate.
Both come from the same revision. See [packaging and verification](docs/device-channels.md),
[Classic setup](docs/device-install.md) and [Native installation and recovery](docs/device-install-native.md).
A successful CI build does not publish a release or switch installed clients.

## Brand assets

[Cloudpiercer identity and application icons](docs/branding/cloudpiercer/README.md).

## Engineering workflow

Two long-lived branches: `dev` for development and CI; `prod` automatically verifies and deploys to the cloud. During the [2.1 transition](https://github.com/uichat-mira/cloudpiercer/issues/17), work on the temporary `beta` branch until the maintainer approves integration into `dev`. See [AGENTS.md](AGENTS.md) for the repository-specific environment exception.

## Identity and deployment boundary

Mira-operated instances integrate Mira ID; independent self-hosted instances remain independent of Mira-operated cloud services. The canonical product and authorization boundaries are defined in [PRODUCT.md](docs/PRODUCT.md). The current standalone vertical is not a Mira ID hosted release.
