import React, { useMemo, useSyncExternalStore } from 'react';
import { getDataSourceSrv, locationService, PluginPage } from '@grafana/runtime';
import { Alert, Combobox, Field, LinkButton, Stack } from '@grafana/ui';
import { CommanderOptions } from './datasource/ConfigEditor';
import { AgentDetail } from './AgentDetail';
import { Configuration } from './Configuration';
import { Fleet } from './Fleet';
import { appHref, appPath, openApp } from './navigation';

function subscribe(update: () => void) {
  return locationService.getHistory().listen(update);
}

function getLocation() {
  return locationService.getLocation();
}

export function App() {
  const { pathname, search } = useSyncExternalStore(subscribe, getLocation);
  const params = new URLSearchParams(search);
  const sources = useMemo(() => getDataSourceSrv().getList({ type: 'minukdev-opampcommander-datasource' }), []);
  const requestedSource = params.get('source');
  const source = requestedSource ? sources.find((item) => item.uid === requestedSource) : sources[0];
  const options = source?.jsonData as CommanderOptions | undefined;
  const fleetOnlyDemo = options?.demo && !options.oauthPassThru && !options.kubernetesURL && !options.demoKubernetes;
  const path = pathname.slice(appPath.length);
  const [, page, resource, name] = path.split('/');
  const configuration = page === 'configuration';
  const agent = page === 'agents' && resource && /^[a-z0-9-]+$/.test(resource) ? resource : undefined;

  return (
    <PluginPage>
      <section aria-label="OpAMP Commander overview" style={{ minWidth: 0 }}>
        <Stack direction="column" gap={2}>
          <h2>{configuration ? 'Configuration' : agent ? 'Agent details' : 'Fleet overview'}</h2>
          {options?.demo && (
            <Alert title="Local demo" severity="info">
              These collectors are connected to a disposable local Commander server.
            </Alert>
          )}
          {sources.length > 0 && (
            <Stack alignItems="end" wrap="wrap" gap={2}>
              <Field label="Namespace data source">
                <Combobox
                  id="fleet-source"
                  value={source?.uid ?? null}
                  options={sources.map((item) => ({ label: item.name, value: item.uid }))}
                  onChange={(item) => openApp(configuration ? '/configuration' : '', item.value)}
                />
              </Field>
              <nav aria-label="Commander">
                <Stack gap={1} wrap="wrap">
                  <LinkButton href={appHref('', source?.uid)} variant="secondary">
                    Fleet
                  </LinkButton>
                  <LinkButton href={appHref('/configuration', source?.uid)} variant="secondary">
                    Configuration
                  </LinkButton>
                </Stack>
              </nav>
            </Stack>
          )}
          {options?.namespace && (
            <p>
              Namespace <strong>{options.namespace}</strong>
            </p>
          )}
          {!source ? (
            <Alert title="Connect Commander" severity="info">
              {requestedSource
                ? 'Select a data source available to your Grafana account.'
                : 'Add an OpAMP Commander data source in Grafana Connections.'}
            </Alert>
          ) : configuration && fleetOnlyDemo ? (
            <Alert title="Configuration requires a Kubernetes demo" severity="info">
              Run <code>make grafana-kind-demo</code> to browse configuration locally with a Grafana account.
            </Alert>
          ) : configuration ? (
            <Configuration
              key={source.uid}
              uid={source.uid}
              resource={resource}
              name={name}
              allowWrites={!!options?.allowWrites}
            />
          ) : agent ? (
            <AgentDetail key={source.uid + agent} uid={source.uid} agent={agent} demo={fleetOnlyDemo} />
          ) : (
            <Fleet key={source.uid} uid={source.uid} />
          )}
        </Stack>
      </section>
    </PluginPage>
  );
}
