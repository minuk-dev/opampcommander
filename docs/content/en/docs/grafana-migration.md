---
title: Move standalone web workflows to Grafana
description: Configure Grafana OIDC and Kubernetes RBAC, then retire the standalone UI
aliases: ["/docs/web/"]
---

Open **OpAMP Commander** in Grafana or go to
`/a/minukdev-opampcommander-app` on your Grafana instance. The
[plugin installation guide](https://github.com/minuk-dev/opampcommander/blob/main/plugins/grafana/README.md)
covers existing Grafana instances and the Commander Helm chart. Releases that
still serve the standalone UI should complete the cutover checks below before
upgrading to a chart that removes it.

| Standalone workflow | Grafana or Kubernetes workflow |
| --- | --- |
| Dashboard, Agent inventory, connection and reported health | Fleet overview shows the selected namespace and counts for the current page. |
| Agent detail, report age, desired and reported config status | Follow an Agent name. The detail shows the reported delivery state, desired and reported hashes, and timestamps. A disconnected Agent may show an older report. |
| Application, host, container, and Agent connections | Fleet and Agent detail show the service name, host name, container ID, and connection information reported by the Agent. These observations are properties of the Agent. |
| AgentGroup membership and configuration | Open **Show matching AgentGroups** from Agent detail to see which selectors match the Agent’s reported attributes. Open a matching group to inspect its spec and controller conditions. |
| Remote configs, schemas, endpoints and packages | Inspect the namespaced CRs in **Configuration**. With writes enabled, create, edit or delete CRs as permitted by Kubernetes RBAC. `kubectl opamp validate`, kubectl, and GitOps remain available. |
| Connection settings and certificates | Keep private values in Kubernetes Secrets and reference them from the configuration CRs. Use the installation's enrollment and certificate rotation procedure. |
| Namespace, users, roles, and bindings | Manage Namespace, Role, and RoleBinding resources with Kubernetes tooling and the configured identity provider. |
| Server inventory and version | Use Kubernetes workload and Service status for gateway topology and image versions, or the private Commander version API for the gateway build. |
| Standalone login, profile, and preferences | Use Grafana sign-in, profile, and preferences. |

## Configure OIDC and namespace permissions

Configure Grafana OAuth with an OIDC provider that returns an ID token. The
Kubernetes API must trust the same issuer and accept the token's audience,
typically the Grafana OAuth client ID. Configure the Kubernetes username
mapping to a verified email with a prefix, for example
`oidc:alice@example.com`. Require a verified email claim at the authenticator
and configure Grafana and Kubernetes for your organization's allowed account
population. Use the actual username or group emitted by Kubernetes in RBAC.
[Grafana OAuth configuration](https://grafana.com/docs/grafana/latest/setup-grafana/configure-access/configure-authentication/generic-oauth/).
[Kubernetes JWT authentication](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#openid-connect-tokens).

Create a data source per namespace with **Forward OAuth Identity** enabled.
Grafana sends the logged-in user's ID token directly to the Kubernetes API.
Configuration reads and writes are Kubernetes API requests. For fleet reads,
Grafana checks a SelfSubjectAccessReview on the virtual namespaced
`runtime.opampcommander.io/agents` resource. This resource is an RBAC target for
the review and has no CRD. The cluster's normal authenticated-user access to
SelfSubjectAccessReview is required. Bind a Role in each authorized namespace:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: commander-grafana-reader
  namespace: collectors
rules:
  - apiGroups: [runtime.opampcommander.io]
    resources: [agents]
    verbs: [get, list]
  - apiGroups: [opampcommander.io]
    resources: [agentgroups, remoteconfigs, remoteconfigschemas, endpoints, agentpackages]
    verbs: [get, list]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: commander-grafana-reader-alice
  namespace: collectors
subjects:
  - kind: User
    apiGroup: rbac.authorization.k8s.io
    name: oidc:alice@example.com
roleRef:
  kind: Role
  apiGroup: rbac.authorization.k8s.io
  name: commander-grafana-reader
```

Enable configuration writes per data source and grant `create`, `patch` or
`delete` only for the CR kinds the operator manages. Edits replace the declared spec only when its resource version still matches.
Kubernetes admission validates the resulting object. A successful write means
Kubernetes saved the spec. Status conditions apply to the generation shown on
the condition. The current Operator validates AgentGroup references and leaves
`Ready=Unknown` until runtime delivery is implemented. Deployments that use
AgentGroups to push configuration or commands must verify delivery and Agent
acknowledgment before cutting over. [AgentGroup runtime delivery tracking](https://github.com/minuk-dev/opampcommander/issues/901)

## Validate and upgrade

1. Record the current chart version, Helm revision, release values and image
   tags for rollback. Keep the existing release in service while you set up
   Grafana alongside it.
2. Enable the Commander runtime API with MongoDB and enroll a rehearsal Agent
   using a scope-bound OpAMP client certificate. Verify the private Fleet list
   and detail routes for that Agent. [Fleet API and enrollment](../runtime-authentication/)
3. Sign two Grafana Viewers into a rehearsal release through the configured
   OIDC provider. Grant one user the namespace RoleBinding shown above. Verify
   that authorized list, detail and configuration requests succeed and the
   other user sees denials for the same data source. Test changes separately
   if you enable writes. The browser suite below checks the read boundary.
4. After the rehearsal passes with the standalone service disabled, update
   bookmarks, remove the top-level `web` settings from your values file, and
   upgrade the production release with those values. Helm removes the
   standalone resources it previously managed. If you need to restore the
   dashboard, roll back to the recorded Helm revision and retain access to
   its images and backend.

### Run the two-user read checks

Save Playwright storage state for each signed-in session in
`plugins/grafana/playwright/.auth/`, using separate browser contexts.
Use a deployment with a known enrolled Agent and an AgentGroup in the target
namespace. From `plugins/grafana/`, run:

```sh
GRAFANA_URL=https://grafana.example.org \
COMMANDER_OIDC_ALLOWED_STATE=playwright/.auth/allowed.json \
COMMANDER_OIDC_DENIED_STATE=playwright/.auth/denied.json \
COMMANDER_OIDC_DATASOURCE_UID=collectors \
COMMANDER_OIDC_AGENT_UID='2d991ea6-df99-42c2-88d0-48f8652d35e5' \
COMMANDER_OIDC_AGENTGROUP=collectors \
npm run e2e -- tests/oidc-rehearsal.spec.ts
```

The storage-state files hold live session credentials. Keep them out of version
control and remove them after the rehearsal.
