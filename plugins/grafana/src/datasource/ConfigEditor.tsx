import React from 'react';
import { DataSourceJsonData, DataSourcePluginOptionsEditorProps } from '@grafana/data';
import { Alert, Button, Field, Input, Switch, TextArea } from '@grafana/ui';

export interface CommanderOptions extends DataSourceJsonData {
  demo?: boolean;
  demoKubernetes?: boolean;
  url?: string;
  namespace?: string;
  allowInsecureHTTP?: boolean;
  oauthPassThru?: boolean;
  kubernetesURL?: string;
  kubernetesCA?: string;
  namespaceUID?: string;
  allowWrites?: boolean;
  tlsAuthWithCACert?: boolean;
}
interface Secrets {
  token?: string;
  tlsCACert?: string;
}

export function ConfigEditor({
  options,
  onOptionsChange,
}: DataSourcePluginOptionsEditorProps<CommanderOptions, Secrets>) {
  const update = (patch: Partial<CommanderOptions>) =>
    onOptionsChange({
      ...options,
      jsonData: { ...options.jsonData, namespace: options.jsonData.namespace || 'default', ...patch },
    });
  return (
    <div style={{ maxWidth: 640 }}>
      <Alert title="Kubernetes authorization" severity="info">
        {options.jsonData.demoKubernetes
          ? 'This local demo uses the Grafana pod’s ServiceAccount to access configuration in its namespace.'
          : 'Sign in to Grafana using OIDC. Kubernetes uses your identity to authorize Agent and configuration requests in this data source’s namespace.'}
      </Alert>
      <Field label="Forward OAuth Identity">
        <Switch
          id="commander-oauth"
          value={!!options.jsonData.oauthPassThru}
          onChange={(event) => update({ oauthPassThru: event.currentTarget.checked })}
        />
      </Field>
      <Field label="Kubernetes API URL">
        <Input
          id="commander-kubernetes-url"
          placeholder="https://kubernetes.default.svc"
          value={options.jsonData.kubernetesURL || ''}
          onChange={(event) => update({ kubernetesURL: event.currentTarget.value })}
        />
      </Field>
      <Field label="Kubernetes CA certificate" description="PEM trust root for a private Kubernetes API.">
        <TextArea
          id="commander-kubernetes-ca"
          value={options.jsonData.kubernetesCA || ''}
          onChange={(event) => update({ kubernetesCA: event.currentTarget.value })}
        />
      </Field>
      <Field label="Enable configuration writes" description="Kubernetes RBAC still checks each write.">
        <Switch
          id="commander-writes"
          value={!!options.jsonData.allowWrites}
          onChange={(event) => update({ allowWrites: event.currentTarget.checked })}
        />
      </Field>
      <Field label="Commander URL">
        <Input
          id="commander-url"
          placeholder="https://commander.example.com"
          value={options.jsonData.url || ''}
          onChange={(event) => update({ url: event.currentTarget.value })}
        />
      </Field>
      <Field label="Namespace">
        <Input
          id="commander-namespace"
          value={options.jsonData.namespace || 'default'}
          onChange={(event) => update({ namespace: event.currentTarget.value })}
        />
      </Field>
      <Field label="Use a private Commander CA">
        <Switch
          id="commander-ca-switch"
          value={!!options.jsonData.tlsAuthWithCACert}
          onChange={(event) => update({ tlsAuthWithCACert: event.currentTarget.checked })}
        />
      </Field>
      {options.jsonData.tlsAuthWithCACert && (
        <Field
          label="Commander CA certificate"
          description={
            options.secureJsonFields?.tlsCACert ? 'Already configured' : 'PEM trust root for the Commander endpoint.'
          }
        >
          <TextArea
            id="commander-ca"
            value={options.secureJsonData?.tlsCACert || ''}
            onChange={(event) =>
              onOptionsChange({
                ...options,
                secureJsonData: { ...options.secureJsonData, tlsCACert: event.currentTarget.value },
              })
            }
          />
        </Field>
      )}
      <Field label="Namespace UID" description="Required for the private Commander fleet connection.">
        <Input
          id="commander-namespace-uid"
          value={options.jsonData.namespaceUID || ''}
          onChange={(event) => update({ namespaceUID: event.currentTarget.value })}
        />
      </Field>
      <Field
        label="Access token (optional)"
        description="Supply a token when the upstream requires bearer authentication."
      >
        <Input
          id="commander-token"
          type="password"
          autoComplete="new-password"
          placeholder={options.secureJsonFields?.token ? 'Configured' : 'Commander access token'}
          value={options.secureJsonData?.token || ''}
          onChange={(event) =>
            onOptionsChange({
              ...options,
              secureJsonData: { ...options.secureJsonData, token: event.currentTarget.value },
            })
          }
        />
      </Field>
      {options.secureJsonFields?.token && (
        <Button
          variant="secondary"
          onClick={() =>
            onOptionsChange({
              ...options,
              secureJsonFields: { ...options.secureJsonFields, token: false },
              secureJsonData: { ...options.secureJsonData, token: '' },
            })
          }
        >
          Reset token
        </Button>
      )}
    </div>
  );
}

export function QueryEditor() {
  return (
    <p>
      Lists the first 100 agents in the configured namespace. Use Fleet overview to navigate additional pages. This is
      current state, not time-series history.
    </p>
  );
}
