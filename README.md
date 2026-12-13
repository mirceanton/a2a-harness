# a2a-harness

A multi-user web app, installable as a PWA, for chatting with models and with specialized Kagent agents and teams through AgentGateway, with approvals, automations, per-user credentials and usage.

"harness" is a working name; the app name is configurable at deploy time.

## Reference

- [Design doc](docs/design.md): architecture, components, credentials, approvals, usage, data model, tech stack, v1 milestones and open questions.
- [Tasks](docs/tasks.md): the implementation split into tasks with dependencies, ready to hand to subagents.
- [Mockups](mockups/README.md): the locked UI for desktop, profile, phone and tablet, as screenshots plus design source.
- [Notification configuration](docs/deploy/checkpoint-3.md): ntfy, Pushover, SMTP and Web Push/VAPID setup.

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and development. Deployment is out of scope: this repo will ship container images, deployed from home-ops with the `bjw-s-labs/app-template` chart.
