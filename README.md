<p align="center">
  <img src="logo.png" alt="OpAMP Commander logo" width="200" />
</p>

# OpAMP Commander

OpAMP Commander is a management platform for OpenTelemetry collectors/agents that
implements the [OpAMP protocol](https://opentelemetry.io/docs/specs/opamp/). It lets
you manage, monitor, and remotely configure a fleet of agents from a central place.

See the [Grafana migration guide](docs/content/en/docs/grafana-migration.md) for installation and namespace access.

## Components

| Component | Path | Description |
|---|---|---|
| **apiserver** | `cmd/apiserver` | Terminates OpAMP connections and serves a private runtime API. |
| **Operator** | `operator/` | Reconciles Kubernetes resources such as AgentGroups. |
| **kubectl opamp** | `cmd/kubectl-opamp` | Uses the Kubernetes API and the selected kubeconfig. |
| **Legacy web** | `web/` | Existing deployments using a separate legacy backend. |
| **Grafana App Plugin** | `plugins/grafana/` | Kubernetes configuration and Fleet migration. |

📖 **Full documentation:** <https://minuk-dev.github.io/opampcommander/>

## How it works

```mermaid
graph TB
    subgraph Clients
        CLI[kubectl]
    end
    subgraph Agents
        Agent[OpenTelemetry Collectors<br/>OpAMP agents]
    end
    subgraph Server[OpAMP Commander]
        K8s[Kubernetes API]
        Operator[Commander Operator]
        API[apiserver]
    end
    DB[(MongoDB)]
    MQ[[Kafka<br/>optional, multi-node]]

    CLI -->|AgentGroup and configuration CRs| K8s
    Operator -->|watch and reconcile| K8s
    Operator -->|private runtime lookup| API
    Agent <-->|OpAMP over WebSocket| API
    API --> DB
    API <-.->|server-to-server events| MQ
```

- Agents connect to the apiserver's OpAMP WebSocket endpoint (`/api/v1/opamp`) for
  bidirectional management.
- Users manage AgentGroups and configuration through the Kubernetes API with Kubernetes RBAC.
- State is persisted in MongoDB (an in-memory store is available for development).
- In multi-node deployments, servers coordinate through Kafka so that a management
  request received by one server can be delivered to an agent connected to another.
  Single-node deployments use an in-memory event bus instead (standalone mode).

Agents are organized into **namespaces**, derived from each agent's
`service.namespace` identifying attribute (defaulting to `default`).

## OpAMP capability support

See the [server and agent capability matrix](docs/content/en/docs/opamp-conformance.md)
([published guide](https://minuk-dev.github.io/opampcommander/docs/opamp-conformance/))
for every capability flag, implementation status, limitations and code references.
Remote configuration and status ingestion are supported; package assignment,
connection negotiation and custom messages have documented gaps.
`AcceptsConnectionSettingsRequest` is intentionally not advertised.

## Quick start

### Prerequisites

- Go 1.25+
- Docker (for MongoDB / Kafka during development)
- Node.js 24+ (to build the Grafana App Plugin)

### Run the apiserver

Standalone mode (in-memory, no MongoDB or Kafka):

```sh
make run-standalone
```

Full development mode (MongoDB + Kafka):

```sh
make run-dev-server
```

Or run directly against a config file:

```sh
go run ./cmd/apiserver/main.go --config ./configs/apiserver/dev.yaml
```

The server listens on `localhost:8080` (API) and `localhost:9090` (management:
health checks, metrics, pprof) by default.

### Use Commander with Kubernetes

Install the [Operator](operator/README.md) and use the selected kubeconfig
to work with the installed resources. See the
[control-plane design](docs/content/en/docs/crd-control-plane.md) for the
AgentGroup management contract.


## Development

### Infrastructure

```sh
make start-dev-services    # start MongoDB + Kafka in Docker
make stop-dev-services     # stop (data preserved)
make clean-dev-services    # stop and remove all data
```

### Build & generate

```sh
make generate        # regenerate Swagger docs + mocks (run before build)
make build-dev       # single-target build via goreleaser
make build           # full goreleaser build
```

### Test & lint

```sh
make unittest        # go test -short ./...
make test            # go test -race ./...
make test-e2e        # E2E tests (requires Docker)
make test-e2e-basic  # E2E tests without Kafka
make test-e2e-conformance  # OpAMP protocol conformance/interop suite
make lint            # golangci-lint
make lint-fix        # golangci-lint --fix
```

For Grafana plugin checks:

```sh
cd plugins/grafana && npm ci && make check && make build
```

### OpAMP interoperability

`make test-e2e-conformance` drives the server over the real OpAMP wire protocol
and asserts each round-trip from both ends. Verified agents:

| Agent | Version | Transports | Verified |
|---|---|---|---|
| [opamp-go](https://github.com/open-telemetry/opamp-go) client (reference agent) | v0.24.0 | WebSocket, HTTP | Registration, capability negotiation, health, remote config → effective config, connection settings offer, restart command, package statuses |
| OpenTelemetry Collector Contrib, `opamp` extension | 0.115.1 | WebSocket | Registration, description, effective config |

Package installation is unsupported: `OffersPackages` is withheld and no
`packages_available` offers are sent. Package status reports are still accepted. The full per-field matrix is in the
[OpAMP conformance](docs/content/en/docs/opamp-conformance.md) doc.

## Kubernetes Operator bootstrap

The new CRD control plane starts in [operator/](operator/README.md), an independent
Kubebuilder project. Its initial AgentGroup and RemoteConfig controllers report
`Ready=Unknown`; Agent delivery and migration are not implemented yet.

## Architecture

The Go code follows **Hexagonal Architecture** wired with **Uber FX** dependency
injection, split into domain / application / adapter layers under
`pkg/apiserver/`. See [`CLAUDE.md`](CLAUDE.md) and the [Grafana plugin setup](plugins/grafana/README.md).

**Service / Store design rule:** Services must remain stateless and contain
business logic and operation orchestration. Stores own resource and session
state, including connections, agents, liveness, caches, and indexes, and provide
safe storage operations through domain ports and secondary adapters. Services
may hold injected dependencies and immutable configuration; mutable state shared
between operations belongs in Stores. See
[Service and Store responsibilities](docs/content/en/docs/overview/_index.md#service-and-store-responsibilities)
for the boundary and current migration status.

## Documentation site

The published docs live under `docs/` and are built with Hugo + the Docsy theme.
See [`docs/README.md`](docs/README.md) to run the site locally.

## License

See [LICENSE](LICENSE). Security policy: [SECURITY.md](SECURITY.md).

## Credits

- Logo artwork: Generated with OpenAI image generation. Used by the project owner.

### Validate Commander CRs with kubectl

Install the plugin from the matching `kubectl-opamp` release archive, or use
the `opamp.yaml` manifest attached to the same [release](https://github.com/minuk-dev/opampcommander/releases)
with Krew:

```sh
kubectl krew install --manifest=opamp.yaml
kubectl plugin list
kubectl opamp --version
```

From source, run `go install ./cmd/kubectl-opamp` and add the Go binary directory
to PATH.

```sh
kubectl opamp validate --context staging -n collectors -f agentgroup.yaml
kubectl opamp validate -f - < remoteconfig.yaml
```

The command submits a strict server-side apply dry run to the selected Kubernetes
API. It supports the five Commander v1alpha1 configuration kinds and checks each
document in a YAML stream independently. A rejected document produces a nonzero
exit status. For server rejections the CLI prints the resource identity and HTTP
status. It suppresses admission warnings and free-form messages that may quote
private configuration. The result reflects the CRDs and admission policies currently
installed in that cluster. It does not predict reconciliation or Agent delivery.

Use `--kubeconfig`, `--context` and `--namespace` after `opamp`. The manifest
namespace takes precedence over the context default, and must match an explicit
`-n`. Native Kubernetes patch/create permissions apply. Use the same command
through `opampctl kube validate` during migration. Existing management commands
remain available under `opampctl`.

Use `kubectl opamp runtime-scope` to resolve the selected namespace and
installation UIDs through the [Kubernetes API](docs/content/en/docs/runtime-authentication.md#check-your-namespace-from-kubectl).
