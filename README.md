# Cloudpiercer · 穿云

Lightweight, high-performance, flexible, self-hosted remote MCP infrastructure for any agent.

## Current milestone

The public HTTPS/WSS single-device vertical slice has been demonstrated with a real Desktop Commander provider. See [accepted evidence, engineering lessons and recovery runbook](docs/hosted-vertical.md). This proves feasibility, not general hosted service readiness.

## Engineering workflow

Two long-lived branches: `dev` for development and CI; `prod` automatically verifies and deploys to the cloud. See [AGENTS.md](AGENTS.md) for the repository-specific environment exception.

## Identity and deployment boundary

- Independent self-hosted deployments must work without Mira ID or any Mira-operated cloud service. Authentication and explicit device/tool authorization remain required.
- Mira-operated hosted deployments must integrate with Mira ID through the existing [Open Platform V1 contract](https://github.com/uichat-mira/cloud-auth/blob/dev/docs/open-platform-protocol-v1.md). Do not create a parallel Mira account system.
- In Mira-operated deployments, Mira ID owns device identity and account-to-device binding. Keep external identity verification separate from Cloudpiercer's resource ownership, session routing and execution authorization. Standalone deployments must supply an independent trusted identity mechanism. Use issuer-qualified subject identities; never infer device access from login alone.
- Reserve a narrow identity-provider integration boundary at the gateway. Keep the deployment instance identity independent from user identity and device identity. Do not couple the transport or execution provider to Mira ID.
- Future hosted integration must follow the current contract for instance registration/discovery, application OAuth, service discovery and instance/resource-bound credentials. Validate issuer, signature, audience/resource, instance, scope and expiration as required by that contract.
- The MCP endpoint remains standards-compliant and available to authorized non-Mira clients. Mira-specific application metadata stays outside MCP wire messages.
- Hosted mode must fail closed if its identity configuration or verification fails; no silent fallback to standalone credentials. Standalone mode must not require a hosted identity account.
- Current Mira ID integration phase: design reservation only. The explicitly authorized, independently credentialed single-device pilot is already deployed; it is not a Mira ID hosted release. Do not implement Mira ID integration, add its runtime dependencies, expose placeholder authentication endpoints, register a live application or deploy the hosted service yet. Freeze concrete interfaces and credential contracts when the corresponding implementation is authorized and the then-current Mira ID contract has been reviewed.
