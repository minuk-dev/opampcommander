# opampcommander Helm chart

Deploys the [OpAMP Commander](https://github.com/minuk-dev/opampcommander)
apiserver — the server OpenTelemetry collectors connect to over OpAMP — and,
optionally, Grafana with the Commander App Plugin.

## Quick start

```sh
make helm-deps
helm install opampcommander ./deploy/charts/opampcommander \
  --namespace opampcommander --create-namespace
```

The defaults install a single apiserver replica with an in-memory store.
For local Agent testing, port-forward over loopback:

```sh
kubectl -n opampcommander port-forward svc/opampcommander-apiserver 8080:8080
```

Connect an Agent to `ws://localhost:8080/api/v1/opamp`.

Verify a release with the bundled connectivity test:

```sh
helm test opampcommander --namespace opampcommander
```

## Optional Grafana

If you are upgrading a release with the standalone dashboard, follow the
[Grafana cutover procedure](../../../docs/content/en/docs/grafana-migration.md#validate-and-upgrade)
before applying this chart.

Grafana is disabled by default. Enabling it uses the pinned Grafana community
subchart and requires Kubernetes >=1.25. It provisions the Commander app and
data source in organization 1. Configure OIDC and namespace RBAC before querying.
The default data source is unconfigured and reports a configuration error.

Build a Grafana image containing the plugin before enabling it:

```sh
cd plugins/grafana
npm ci
make image IMAGE=opampcommander-grafana:dev
cd ../..
# For a local kind cluster: kind load docker-image opampcommander-grafana:dev --name <cluster>
# For a remote cluster: tag/push to your registry and override grafana.image below.
make helm-deps
helm upgrade --install commander ./deploy/charts/opampcommander \
  --namespace commander --create-namespace \
  -f deploy/charts/opampcommander/ci/grafana-values.yaml
kubectl -n commander port-forward svc/commander-grafana 3300:80
```

Open `http://127.0.0.1:3300/a/minukdev-opampcommander-app`. Sign in as `admin`;
read the generated password with:

```sh
kubectl -n commander get secret commander-grafana \
  -o jsonpath='{.data.admin-password}' | base64 -d; echo
```

The example explicitly allows the two unsigned preview plugin IDs. Use signed
plugins for production.
There is no published Commander Grafana image yet. `make image` builds for the
local Docker architecture; build/push the image for your cluster's architecture.
Custom images must retain the bundled plugin at `/opt/opampcommander/plugins` so
Grafana's data volume cannot hide it. No plugins are downloaded at startup.

Configure Grafana OIDC and namespace roles using the [migration guide](../../../docs/content/en/docs/grafana-migration.md). Then provision the data source. For a private upstream that also requires a bearer token, mount it from a Secret:

```yaml
grafana:
  envValueFrom:
    COMMANDER_ACCESS_TOKEN:
      secretKeyRef:
        name: commander-grafana-access
        key: token
  datasources:
    opampcommander.yaml:
      apiVersion: 1
      datasources:
        - name: OpAMP Commander
          uid: opampcommander-preview
          type: minukdev-opampcommander-datasource
          access: proxy
          orgId: 1
          editable: false
          jsonData:
            url: https://commander.example.com
            kubernetesURL: https://kubernetes.default.svc
            kubernetesCA: |
              <Kubernetes API CA PEM>
            oauthPassThru: true
            namespace: collectors
            namespaceUID: "<collectors Namespace UID>"
          secureJsonData:
            token: $COMMANDER_ACCESS_TOKEN
```

The optional Secret must exist in the Grafana namespace. Restart Grafana after rotating it so provisioning reads the replacement token. Kubernetes authorizes each request with the Grafana user’s OIDC identity.

All `grafana.*` values pass through to the [community chart](https://github.com/grafana-community/helm-charts/tree/main/charts/grafana).
Set `grafana.image.registry`, `repository` and `tag` for your registry. Anonymous
access, ingress and persistence are disabled by default; no cluster RBAC or
service-account token is required. Use `grafana.admin.existingSecret` (keys
`admin-user` and `admin-password`) for GitOps installs. Enable
`grafana.persistence.enabled` to retain dashboards/settings and choose a storage
class that supports the Grafana pod's fsGroup 472. The Grafana image version is
independent of the Commander chart's appVersion.

`grafana.extraConfigmapMounts` contains the app provisioning mount; preserve that
entry when adding mounts. Provisioning files are read at startup, so restart the
Grafana deployment after changing them. To use an existing Grafana installation,
leave `grafana.enabled=false` and install the plugin there separately.

### Self-hosted OAuth development with Dex

The [OIDC values example](examples/grafana-oidc.yaml) deploys Dex and Grafana in
one release and provisions an OAuth-enabled Configuration data source. Dex uses
local accounts and in-memory signing keys and sessions for a disposable rehearsal.
Choose a separate development cluster or namespace. The regular Grafana values
also support using your organization's identity provider.

Choose HTTPS URLs the browser, Grafana Pod, and Kubernetes API server can reach.
For local port forwarding, use the development host's reachable IP or hostname.
Set `HOST` to that address before running the commands below.
Prepare TLS key pairs for the Dex and Grafana addresses, with the corresponding
hostnames or IPs in the certificates' SANs. The example expects a common test CA
trusted by the browser. Tools such as [mkcert](https://github.com/FiloSottile/mkcert)
can generate the test certificates.

Build and load `opampcommander-grafana:dev` as above. Install the Commander CRDs
and prepare the namespace and Secrets. Enter a different test password for each
`htpasswd` command. Keep the CA private key outside all Secrets and mounts.

```sh
kubectl apply --server-side -k operator/config/crd
kubectl create namespace commander-auth

# Keep the generated credentials in a private directory.
umask 077
oidc_credentials=$(mktemp -d)
openssl rand -hex 32 | tr -d '\n' > "$oidc_credentials/client-secret"
htpasswd -nBC 10 alice | cut -d: -f2 | tr -d '\n' > "$oidc_credentials/alice-hash"
htpasswd -nBC 10 bob | cut -d: -f2 | tr -d '\n' > "$oidc_credentials/bob-hash"
kubectl -n commander-auth create secret generic commander-oidc-credentials \
  --from-file="$oidc_credentials"
kubectl -n commander-auth create secret tls commander-dex-tls \
  --cert=dex.crt --key=dex.key
kubectl -n commander-auth create secret generic commander-grafana-tls \
  --from-file=tls.crt=grafana.crt --from-file=tls.key=grafana.key --from-file=ca.crt=test-ca.crt

make helm-deps
helm upgrade --install commander-auth ./deploy/charts/opampcommander \
  --namespace commander-auth \
  -f deploy/charts/opampcommander/examples/grafana-oidc.yaml \
  --set-string global.opampcommanderOIDC.issuerURL="https://${HOST}:3556" \
  --set-string global.opampcommanderOIDC.grafanaURL="https://${HOST}:3443"
```

Run the forwards in separate terminals, with `HOST` set to the development
machine's reachable IP. For a cluster with ingress, route the HTTPS URLs
to the corresponding services instead.

```sh
kubectl -n commander-auth port-forward --address "$HOST" svc/commander-auth-dex 3556:443
kubectl -n commander-auth port-forward --address "$HOST" svc/commander-auth-grafana 3443:443
```

Configure the Kubernetes API server to trust the Dex issuer and the test CA.
On Kubernetes 1.34+, the relevant `AuthenticationConfiguration` looks like
this. Set `--authentication-config` on the API server and use the exact issuer
URL configured in Helm. For managed clusters, use the platform's OIDC setup.
[Kubernetes authentication configuration](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#authentication-configuration-from-a-file)

```yaml
apiVersion: apiserver.config.k8s.io/v1
kind: AuthenticationConfiguration
jwt:
  - issuer:
      url: https://dex.example.test:3556
      audiences: [grafana-opamp-local]
      certificateAuthority: |
        <test CA PEM>
    claimValidationRules:
      - expression: 'claims.?email_verified.orValue(false) == true'
        message: a verified email is required
    claimMappings:
      username:
        claim: email
        prefix: 'oidc:'
```

Grant Alice access to a test resource and leave Bob without a binding.

```sh
kubectl -n commander-auth create role commander-config-editor \
  --verb=get,list,create,patch,delete --resource=remoteconfigs.opampcommander.io
kubectl -n commander-auth create rolebinding commander-config-alice \
  --role=commander-config-editor --user=oidc:alice@example.test
```

Open `/a/minukdev-opampcommander-app/configuration/remoteconfigs` at the
Grafana URL and choose **Sign in with Dex**. Both accounts sign in as Grafana
Viewers. Alice can open and modify RemoteConfigs, and Bob receives a Kubernetes
`403`. Use separate browser profiles for the two users. The configuration-only
example turns off the Commander apiserver. To rehearse Fleet with OAuth, use the
[migration guide](../../../docs/content/en/docs/grafana-migration.md).

## A real Commander install

Two things must change for anything beyond a demo: persistence and secrets.

```yaml
# values.yaml
apiserver:
  replicaCount: 3
  config:
    database:
      type: mongodb
      # A replica set is required — the server uses transactions.
      endpoints:
        - "mongodb://mongodb-0.mongodb:27017,mongodb-1.mongodb:27017/?replicaSet=rs0"
      databaseName: opampcommander
      ddlAuto: true
    event:
      # Required with more than one replica, so a management request handled by
      # one replica reaches an agent connected to another.
      type: kafka
      kafka:
        brokers: ["kafka-0.kafka:9092"]
        topic: "prod.opampcommander.events"
  ingress:
    enabled: true
    className: nginx
    annotations:
      # The OpAMP endpoint is a long-lived WebSocket.
      nginx.ingress.kubernetes.io/proxy-read-timeout: "3600"
      nginx.ingress.kubernetes.io/proxy-send-timeout: "3600"
    hosts:
      - host: api.opampcommander.example.com
```

The Ingress serves only the OpAMP path on the configured hosts.

The chart refuses to render combinations that cannot work — more than one
replica on the in-memory store or the in-memory event bus, `type: mongodb` with
no endpoints, `type: kafka` with no brokers — rather than installing something
subtly broken.

Ready-made permutations live in [`ci/`](ci/) and are rendered on every CI run.

### Chart does not deploy MongoDB or Kafka

Both are stateful, opinionated, and usually already operated elsewhere, so the
chart only points at them. Install them separately (an operator, a cloud
service, or a dependency chart of your own) and set the endpoints above.

## Configuration

`apiserver.config` is rendered verbatim into a ConfigMap and mounted at
`/etc/opampcommander/config/config.yaml`. Every key documented in the
[configuration guide](https://minuk-dev.github.io/opampcommander/docs/configuration/) is
accepted there; the chart does not maintain a parallel schema.

Two things are handled outside that map:

- **Credentials** come from a Secret as environment variables, which the server
  reads with a higher precedence than the config file. Never put them in
  `apiserver.config` — a ConfigMap is world-readable to anything in the
  namespace.
- **Ports** are derived from `apiserver.config.address` and
  `apiserver.config.management.address`, so the container ports, probes and
  Service can never drift from what the process actually binds. Both must bind
  `0.0.0.0`, not `localhost`, or the pod is unreachable.

### API access and runtime identity

The apiserver Service is ClusterIP. The optional chart Ingress forwards only
`/api/v1/opamp` on each configured host. Restrict access to the private REST
API to trusted workloads. Users manage resources through the Kubernetes API.

For installation binding, set the three `apiserver.config.runtimeAPI`
coordinates as shown in [the runtime values example](ci/runtime-identity-values.yaml).
Use the live installation ConfigMap UID and preserve it across upgrades.
Set `apiserver.serviceAccount.automountServiceAccountToken: true` and use a
dedicated ServiceAccount. The chart grants that account `get` on Namespaces
and on the named ConfigMap in the installation namespace. The installer's
credentials must be authorized to create those bindings.

The apiserver verifies the live anchor and, with MongoDB, checks the database
binding before serving traffic. If installation settings are supplied only
through an external config or environment variables, provision the permissions
described in the [runtime identity guide](../../../docs/content/en/docs/runtime-authentication.md).

Kubernetes users manage Agent behavior through namespaced `AgentGroup` resources.
Read-only Agent views and AgentGroup action delivery are separate parts of the
cutover.

### Mounted secret files

To read credentials from a Secret volume instead of injecting their values as
pod environment variables, use [ci/secret-files-values.yaml](ci/secret-files-values.yaml):

```sh
helm upgrade --install opampcommander ./deploy/charts/opampcommander \
  -f ./deploy/charts/opampcommander/ci/secret-files-values.yaml
```

Create the referenced `opampcommander-secret-files` Secret in the release
namespace first, with every key named in the example. `databaseURI` holds one
complete MongoDB URI, including any replica-set host list. The example reuses
`extraEnv`, `extraVolumes`, and `extraVolumeMounts`; credentials never enter the
chart ConfigMap. Mount files readable by the pod's configured user/group.

Keep `secrets.create: false` and `secrets.existingSecret: ""` in file mode so the
chart does not inject direct secret environment values, which would take
precedence over `_FILE`. A missing or empty selected file prevents startup.
Restart the deployment after changing mounted secrets; values are read at startup.

### Secrets

| Secret key | Environment variable | Purpose |
|---|---|---|
| `directAuthToken` | `EVENT_DIRECT_AUTHTOKEN` | Pre-shared token between direct-event peers |

For direct events, supply a managed Secret through
`apiserver.secrets.existingSecret`, or set `apiserver.secrets.create` and
provide the token. Helm can carry an existing token forward on upgrade.
A render-only workflow must provide the token explicitly or use a managed Secret.

### Multi-replica coordination

| `event.type` | What it needs | Notes |
|---|---|---|
| `inmemory` | nothing | Single replica only |
| `kafka` | a broker | Events are broadcast; every replica filters |
| `direct` | nothing | Peers dial each other; exactly one replica receives |

In `direct` mode the chart opens `apiserver.containerPorts.direct` (8081) and
advertises `$(POD_IP):8081` from the downward API, so peers can resolve each
other through the server registry with no extra configuration. Set
`apiserver.secrets.directAuthToken` unless the cluster network is trusted.

## Monitoring

Health, metrics and pprof are served on a second port, which the chart puts on
its own `<release>-apiserver-management` Service, **always ClusterIP**. It is
separate from the API Service on purpose: Kubernetes publishes every port of a
NodePort or LoadBalancer Service externally, so sharing one Service would expose
pprof on a node port — or on the internet — the moment `apiserver.service.type`
changed.

`apiserver.serviceMonitor.enabled` creates a Prometheus Operator ServiceMonitor
against that Service, using the path from
`apiserver.config.management.metric.prometheus.path`.

## Values

See [`values.yaml`](values.yaml); every key is commented. The most commonly
changed ones:

| Key | Default | Description |
|---|---|---|
| `apiserver.replicaCount` | `1` | apiserver replicas |
| `apiserver.image.tag` | `""` | Defaults to the chart's appVersion |
| `apiserver.config` | see values | Contents of the apiserver `config.yaml` |
| `apiserver.existingConfigMap` | `""` | Use a ConfigMap you manage instead |
| `apiserver.secrets.existingSecret` | `""` | Use a Secret you manage instead |
| `apiserver.ingress.enabled` | `false` | Expose only the OpAMP endpoint |
| `apiserver.serviceMonitor.enabled` | `false` | Prometheus Operator scrape config |
| `apiserver.autoscaling.enabled` | `false` | HPA for the apiserver |

## Development

```sh
make helm-lint       # helm lint across every ci/ permutation
make helm-template    # render each permutation to stdout
```
