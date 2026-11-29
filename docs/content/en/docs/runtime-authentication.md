---
title: Runtime installation and namespace identity
description: Configure the private runtime API and bind its data to a Kubernetes installation
---

Users manage Commander through the Kubernetes API with Kubernetes RBAC. The
Commander apiserver serves an internal REST API for trusted workloads and an
OpAMP endpoint for Agents. Protect internal routes at the network boundary.
If infrastructure exposes an internal route, enforce caller access there.

The Operator uses `GET /api/runtime/v1/namespaces/{name}` over HTTPS to verify
the Kubernetes identities of the installation and namespace:

```json
{"name":"collectors","namespaceUID":"<namespace UID>","installationUID":"<anchor ConfigMap UID>"}
```

## Apiserver setup

Run the apiserver inside Kubernetes with its own ServiceAccount. Configure the
three coordinates of the installed anchor:

```yaml
runtimeAPI:
  installationNamespace: opampcommander-operator-system
  installationName: opampcommander-operator-opamp-installation
  installationUID: "<existing ConfigMap metadata.uid>"
```

All three coordinates are required together. Leave them empty for deployments
without Kubernetes installation binding. The corresponding flags are
`--runtimeAPI.*`, with environment variables such as `RUNTIMEAPI_INSTALLATIONUID`.
Keep the configured UID across restarts and upgrades.

With MongoDB, the apiserver verifies the installation
before running schema migrations or serving traffic. On first startup with
`database.ddlAuto=true`, it records the configured UID in the unsharded
`runtime_metadata` collection using a majority write. With automatic DDL
disabled, provision this document in the apiserver database once, using the live
anchor UID and a majority write concern:

```javascript
db.runtime_metadata.insertOne({ _id: "installation", uid: "<anchor UID>" }, { writeConcern: { w: "majority" } })
```

Back up this document with the Agent data. If a restored cluster has a different
anchor UID, startup stops even when the new UID matches the apiserver configuration.
Recovery requires an explicit migration of installation identity. Recording the
installation does not enroll existing Agents or assign them to namespaces.

The apiserver ServiceAccount needs `get` on core Namespaces and `get` on the
anchor ConfigMap. Scope the ConfigMap permission to the anchor name in its
namespace. A request rechecks the anchor and the target Namespace's
`opampcommander.io/installation-uid` label. A missing Namespace returns 404.
An unassigned, foreign or terminating namespace returns 403. An unavailable
or replaced anchor returns 503. Recreating a namespace gives it a fresh UID.
Agent reads and work derived from AgentGroups validate the enrolled namespace
and installation UIDs independently.

## Enroll an Agent for Fleet

Enable [OpAMP client certificate authentication](../configuration/#opamp-mutual-tls)
on every gateway replica and configure the runtime API with MongoDB. Have your
trusted client CA issue a certificate with the Agent's UUID in the subject
common name and exactly one Commander scope URI SAN of the form
`urn:opampcommander:agent:<installation-uid>:collectors:<namespace-uid>`.
Here `collectors` is the namespace name. Use the current UIDs from the runtime
identity endpoint. Restrict the CA's signing policy so an Agent cannot request
another Agent's UUID or a namespace outside its assigned scope.

The gateway validates both UIDs against Kubernetes at admission. The first
authenticated message for a new UUID pins that scope to the Agent record. A
subsequent message must use a certificate carrying the same scope. A namespace
attribute reported in the OpAMP message does not change that binding. A
namespace recreated with the same name has a new scope. Existing connections
can still update only the previous record, which has already disappeared from
Fleet for the new namespace. Reconnecting with a certificate for the previous
namespace UID fails.

Upgrade all replicas before issuing scoped credentials. Use newly enrolled
UUIDs for the Fleet rollout and keep the existing dashboard available during
migration. Legacy Agent records have no verified namespace binding and are
excluded from Fleet. Commander pins the initial client certificate. Plan
replacement enrollment with a new UUID for this rollout. In-place rotation via
native AgentGroups depends on runtime delivery support.

## Read Fleet inventory

On a Mongo-backed installation, trusted workloads can call these private HTTPS
routes. The Grafana backend checks the signed-in user's Kubernetes RBAC before
making either call. Protect the routes from direct user access at the network
boundary. The Helm chart's public ingress exposes only `/api/v1/opamp`.

```text
GET /api/runtime/v1/namespaces/{name}/agents?installationUID=...&namespaceUID=...
GET /api/runtime/v1/namespaces/{name}/agents/{instanceUID}?installationUID=...&namespaceUID=...
```

Both routes require the current installation and namespace UIDs and use them in
the Mongo query. Use the canonical Agent UUID in the detail path. The list
supports `limit` from 1 to 100, `q` for an Agent UUID prefix, `connected=true`
for currently connected Agents, and `continue` from the previous response's
`metadata.continue` with the same scope and filters. An empty token ends the
list. Both routes return connection and health status and configuration hashes.
Detail also supplies the Agent attributes used for AgentGroup selector preview
in Grafana. Raw configuration and certificate data stay in Commander.

With `database.ddlAuto=false`, the Mongo administrator can create the Fleet
pagination index on `agents` before enabling the app:

```javascript
db.agents.createIndex(
  { "metadata.installationUID": 1, "metadata.namespaceUID": 1, "metadata.namespace": 1, "metadata.instanceUidString": 1 },
  { partialFilterExpression: { "metadata.installationUID": { $exists: true }, "metadata.namespaceUID": { $exists: true } } }
)
```

## Read an Agent enrollment

On a Mongo-backed installation, the internal endpoint
`GET /api/runtime/v1/namespaces/{name}/agent-enrollments/{instanceUid}` reads a
stored enrollment scoped to the live namespace and installation UIDs. The
response includes the Agent instance UID and the ServiceAccount UID recorded
at enrollment. A lookup in a recreated namespace returns 404 for a record
bound to its previous UID. The runtime HTTP API provides read access for this
resource. User-directed changes follow the
[AgentGroup management contract](../crd-control-plane/#agent-management).

New bindings use the `agent_enrollments` collection. With MongoDB sharding
enabled, the full installation, namespace, and Agent identity is hashed through
the composite `_id` shard key. With automatic DDL disabled, create the
`{ _id: "hashed" }` index and shard `<database>.agent_enrollments` with that
key through `mongos` before starting the gateway. Setting `sharding.enabled`
with `ddlAuto: false` leaves schema management to the database administrator.
Automatic DDL fails startup if the existing shard key conflicts with the plan.

A binding written by an older release under `runtime_metadata` remains readable
and keeps its recorded owner. Back up both collections. When upgrading from a
release with the old HTTP registration path, fence the old registration writers
before switching collections. Each version writes to a different collection.

## Check your namespace from kubectl

Use `kubectl opamp runtime-scope` to check the namespace assignment against the
installed identity anchor. The command reads the Namespace and installation
ConfigMap through the Kubernetes API using the selected kubeconfig:

```sh
kubectl opamp runtime-scope --context staging --namespace collectors \
  --installation-namespace opampcommander-operator-system \
  --installation-name opampcommander-operator-opamp-installation -o json
```

With no `--namespace`, the command uses the context's namespace. Grant `get` on
the named core Namespace at cluster scope and `get` on the anchor ConfigMap in
its namespace. Restrict both grants with `resourceNames`. The result covers
Kubernetes ownership. Gateway readiness and MongoDB state are separate checks.
The output formats are `text` (default), `json`, and `yaml`. The same command is
available as `opampctl kube runtime-scope`.
