# OpAMP Commander for Grafana

The Grafana App Plugin provides namespace-scoped fleet status, Agent details,
and Kubernetes configuration. See the [standalone UI migration guide](../../docs/content/en/docs/grafana-migration.md)
for the workflow inventory and Kubernetes RoleBinding examples.

## Install and upgrade

Use Grafana 13.2 or newer. CI checks the supported packaging on 13.2.0 and
13.2.3. With Node.js 24 LTS and Go, run `npm ci && make build` in this
directory. Install the whole `dist/` directory in Grafana's plugin directory
as `minukdev-opampcommander-app`, preserving its nested data source and Linux
amd64/arm64 binaries. Sign the plugin for production according to Grafana's
[plugin signing requirements](https://grafana.com/developers/plugin-tools/publish-a-plugin/sign-a-plugin).
For isolated development, explicitly allow the unsigned app and data source
IDs `minukdev-opampcommander-app,minukdev-opampcommander-datasource`.

Enable the app in Grafana or provision it using
[`provisioning/plugins/apps.yaml`](provisioning/plugins/apps.yaml). Restart
Grafana after installation, after replacing the whole plugin directory during
an upgrade, and after any manifest change. For Kubernetes deployments, the
[Commander Helm chart](../../deploy/charts/opampcommander/README.md#optional-grafana)
can deploy a Grafana image containing the app.

## Connect Kubernetes and Commander

Configure Grafana with an OIDC provider whose ID token Kubernetes accepts.
Choose an **OpAMP Commander** data source per namespace and set:

| Setting | Value |
| --- | --- |
| Forward OAuth Identity | Enable for OAuth sessions. |
| Kubernetes API URL | Trusted HTTPS Kubernetes API endpoint for Commander's cluster. |
| Kubernetes CA certificate | PEM CA if the Kubernetes endpoint uses a private CA. |
| Namespace | Kubernetes namespace managed by Commander. |
| Commander URL | Private HTTPS Commander service or access-controlled HTTPS proxy for the fleet views. |
| Namespace UID | `kubectl get namespace <name> -o jsonpath='{.metadata.uid}'`. |
| Enable configuration writes | Off by default. Kubernetes checks the caller's permission for each operation. |

A private CA for Commander can be configured separately. An upstream access
token is optional and applies only to the private Commander service. Store
it in Grafana's encrypted data source settings. Grafana sends the OIDC ID token
only to Kubernetes. Kubernetes permissions come from the user's actual
identity. Grafana needs no Kubernetes ServiceAccount credential. Keep Grafana
Enterprise query and resource caching disabled for Commander data sources so
each request reaches the user's Kubernetes authorization check.
[Grafana data source caching](https://grafana.com/docs/grafana/latest/administration/data-source-management/#query-and-resource-caching).

Production Fleet uses a Mongo-backed Commander runtime serving
`GET /api/runtime/v1/namespaces/{name}/agents` and its `/{instanceUID}`
detail route. Grafana obtains the installation UID and checks the configured
namespace UID through the [runtime identity endpoint](../../docs/content/en/docs/runtime-authentication.md).
It sends both UIDs to Fleet and verifies the UIDs on every Agent record. Enroll
Agents with the scope-bound client certificates documented in the runtime guide
before rehearsing the Grafana cutover. Keep the legacy web dashboard available
until the OAuth and Kubernetes RBAC checks pass in your deployment.

The fleet displays up to 100 Agents per page, with a 10-second timeout and a
4 MiB upstream response cap. Detail displays selected identities and status
fields, including configuration acknowledgment. Raw effective configuration,
resolved secrets and upstream error bodies stay outside the browser.
Configuration lists use metadata only. Details show the declared spec and
current conditions. Store confidential inputs in Kubernetes Secrets and use
references in CRs.

## Local fleet demo

Requirements: Node.js 24 LTS, npm 11, Go 1.26.5+, Python 3, Docker Compose v2.

From the repository root:

```sh
make grafana-demo
# Open http://127.0.0.1:3300/a/minukdev-opampcommander-app
make grafana-demo-logs
make grafana-demo-stop
```

This builds the plugin and current Commander server, then starts an in-memory
Commander and two real OpenTelemetry Collectors, then stops one to demonstrate
both connected and disconnected states. The page labels them as a local
demo. They report through OpAMP to the disposable Commander server. Grafana reads
the private demo REST endpoint. Restarting the demo resets the Commander fleet.
Host ports bind to loopback. Set `GRAFANA_PORT` (default 3300) or
`COMMANDER_DEMO_PORT` (default 3301) to override them.

Run the live browser checks with:

```sh
cd plugins/grafana
npx playwright install chromium
COMMANDER_DEMO=1 npm run e2e
```

Only this demo stack is removed by `make grafana-demo-stop`. The Go memory target
is 128 MiB for Grafana (`GRAFANA_GOMEMLIMIT` overrides it), 128 MiB for Commander,
and 64 MiB per demo Collector. These are GC targets. The demo also caps Grafana at 512 MiB
(`GRAFANA_DEMO_MEMORY_LIMIT` overrides the container limit). Unrelated Grafana data-source
backends are disabled in this disposable demo to keep it usable on small Docker VMs.

## Local Kubernetes development

With Docker, kind, kubectl, and Helm installed, run from the repository root:

```sh
make grafana-kind-demo
```

The command selects the local kind cluster named `kind` (override with
`KIND_CLUSTER`), installs Commander CRDs, and provisions a Grafana data source
with Fleet and Configuration in `opamp-grafana-demo`. Open the loopback URL
printed by the command and sign in with the Grafana admin account. The
command also prints how to read the generated password. Use `GRAFANA_PORT` if
port 3300 is busy.

Grafana uses its pod's projected ServiceAccount token for the demo data source
and can access Commander CRs in its own namespace. Configuration is read-only
by default. Run `GRAFANA_KIND_WRITES=1 make grafana-kind-demo` to enable local
CRUD against real Kubernetes resources. This sets both data source write
access and the corresponding verbs on the demo Role. The Operator is needed
for reconciliation of configuration changes.

### Rehearse OAuth locally

Use the [Helm Dex example](../../deploy/charts/opampcommander/README.md#self-hosted-oauth-development-with-dex)
to deploy the identity provider, Grafana, and the Configuration data source
together in a development cluster. The example loads the test CA into
Grafana's trust store for both OAuth and JWKS retrieval. The
[migration guide](../../docs/content/en/docs/grafana-migration.md) covers the
HTTPS Commander runtime and a two-user Fleet test.

## Development checks

Run `npm ci && make check && make build` in this directory. Run `make serve`,
then `npm run e2e` to check the unconfigured Grafana app. The demo uses a
disposable local server and explicitly provisions a data source in demo mode.

The Go plugin module is separate from the server. Frontend builds use webpack
and the SDK's Mage targets install the binaries under `dist/datasource/`.
