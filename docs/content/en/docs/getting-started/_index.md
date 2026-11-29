---
title: "Getting Started"
linkTitle: "Getting Started"
weight: 1
type: docs
description: >
  Install OpAMP Commander, run the apiserver, and connect your first agent.
---

## What you'll set up

OpAMP Commander has three components:

- **apiserver** — the server agents connect to and that exposes the management REST API.
- **opampctl** — the command-line client.
- **Grafana App Plugin** — the [Kubernetes UI migration](../grafana-migration/).

This guide gets the apiserver running and `opampctl` talking to it.

## Prerequisites

- Go 1.25 or later
- Docker (to run MongoDB, and Kafka for multi-node mode)
- Node.js 24+ (to build the Grafana App Plugin)

## Get the source

```bash
git clone https://github.com/minuk-dev/opampcommander.git
cd opampcommander
```

## Run the apiserver

The Makefile wraps the common workflows.

### Standalone mode (single node)

Runs against MongoDB only, with an in-memory event bus — no Kafka required:

```bash
make run-standalone
```

### Development mode (with Kafka)

Starts MongoDB **and** Kafka in Docker, then runs the server:

```bash
make run-dev-server
```

### Run directly

You can also run the binary against a config file:

```bash
go run ./cmd/apiserver/main.go --config ./configs/apiserver/dev.yaml
```

By default the server listens on:

- `localhost:8080` — REST API and the OpAMP WebSocket endpoint (`/api/v1/opamp`)
- `localhost:9090` — management endpoints (`/healthz`, `/readyz`, metrics, pprof)

See the [Configuration guide](/docs/configuration/) for every available option.

## Install opampctl

```bash
go install github.com/minuk-dev/opampcommander/cmd/opampctl@latest
```

Or build from the repository:

```bash
go build -o opampctl ./cmd/opampctl
```

Create a configuration file and verify the connection:

```bash
opampctl config init     # writes ~/.config/opampcommander/opampctl/config.yaml
opampctl whoami
opampctl get agent
```

See the [CLI reference](/docs/cli/) for the full command set.

## Connect an agent

Point any OpAMP-capable OpenTelemetry Collector at the server's WebSocket endpoint:

```yaml
extensions:
  opamp:
    server:
      ws:
        endpoint: ws://localhost:8080/api/v1/opamp
```

The agent's `service.namespace` resource attribute determines its namespace
(defaulting to `default`).

## Next steps

- Deploy on Kubernetes with the [Helm chart](/docs/deployment/)
- Configure the server in the [Configuration guide](/docs/configuration/)
- Explore the [REST API](/docs/api/)
- Learn the [CLI commands](/docs/cli/)

### Collector namespace reporting

Commander reads a non-empty `service.namespace` identifying attribute first,
then falls back to the non-identifying attribute used by the Collector extension.
If neither is provided, a new agent uses `defaultNamespace`; an existing agent
keeps its namespace. Conflicting values preserve the identifying value.

For a directly connected Collector, configure:

```yaml
extensions:
  opamp:
    agent_description:
      non_identifying_attributes:
        service.namespace: production
```

Alternatively enable `agent_description.include_resource_attributes` and set
`service.namespace` in the Collector's own telemetry resource. The extension
forwards those additional resource attributes as non-identifying attributes.
This attribute controls grouping, not enrollment authorization: configure agent
connection authentication and REST RBAC separately. Existing authenticated UID
and certificate bindings are retained when the description changes.
