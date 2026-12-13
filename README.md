# a2a-harness

A multi-user web app, installable as a PWA, for chatting with models and with specialized Kagent agents and teams through AgentGateway, with approvals, automations, per-user credentials and usage.

"harness" is a working name; the app name is configurable at deploy time.

## Reference

- [As-built design](docs/design.md): shipped scope, decisions and changes from the original design.
- [Architecture overview](docs/architecture/README.md): component diagram and repository ownership.
  - [Identity and authorization](docs/architecture/identity-and-auth.md), [Chat and agents](docs/architecture/chat-and-agents.md), [Approvals and automations](docs/architecture/approvals-and-automations.md), [Credentials](docs/architecture/credentials.md)
  - [Usage and budgets](docs/architecture/usage-and-budgets.md), [Notifications](docs/architecture/notifications.md), [Sharing](docs/architecture/sharing.md), [Voice](docs/architecture/voice.md), [PWA and mobile](docs/architecture/pwa-and-mobile.md)
  - [Data model](docs/architecture/data-model.md), [Request flows](docs/architecture/request-flows.md), [Decisions](docs/architecture/decisions.md), [Known limitations](docs/architecture/known-limitations.md)
- [Tasks](docs/tasks.md): historical implementation tasks and checkpoint checks.
- [Operator guide](docs/operations.md): deploy and run it: images, every environment variable, an example `app-template` values file, Keycloak, AgentGateway (budgets, tracing), Kagent, MCP credential modes, usage, branding, backups and retention.
- [Mockups](mockups/README.md): design references for desktop, profile, phone and tablet.
- [Notification configuration](docs/deploy/checkpoint-3.md): ntfy, Pushover, SMTP and Web Push/VAPID setup.

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and development. This repo ships container images (frontend, backend api/worker, generic agent); deploying them, for example with the `bjw-s-labs/app-template` chart, is covered in the [operator guide](docs/operations.md).
