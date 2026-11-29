import React, { useState } from 'react';
import { Alert, Button, LinkButton, Stack, useStyles2 } from '@grafana/ui';
import { css } from '@emotion/css';
import { appHref, resourceURL } from './navigation';
import { useResource } from './useResource';

interface Agent {
  name: string;
  uid: string;
  type: string;
  connection: string;
  connectionType?: string;
  health: string;
  lastReported?: string;
  configStatus: string;
  desiredHash?: string;
  reportedHash?: string;
  lastConfigReport?: string;
  lastConfigFailure?: string;
  application?: string;
  host?: string;
  container?: string;
}

export function AgentDetail({ uid, agent, demo }: { uid: string; agent: string; demo?: boolean }) {
  const [showGroups, setShowGroups] = useState(false);
  const result = useResource<Agent>(resourceURL(uid, `agents/${encodeURIComponent(agent)}`));
  const item = result?.data;
  const style = useStyles2((theme) =>
    css({
      display: 'grid',
      gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 240px), 1fr))',
      gap: theme.spacing(2),
      '& dt': { color: theme.colors.text.secondary },
      '& dd': { overflowWrap: 'anywhere', margin: 0 },
    })
  );

  return (
    <Stack direction="column" gap={2}>
      <div>
        <LinkButton href={appHref('', uid)} icon="arrow-left" variant="secondary">
          Back to fleet
        </LinkButton>
      </div>
      {!result && <p role="status">Loading Agent…</p>}
      {result?.error && (
        <Alert title="Unable to load Agent" severity="error">
          {result.error}
        </Alert>
      )}
      {item && (
        <>
          <h3>{item.name}</h3>
          {item.connection !== 'Connected' && (
            <Alert title="Last reported status" severity="info">
              Health and configuration acknowledgment may be stale until the Agent reports again.
            </Alert>
          )}
          <dl className={style}>
            {[
              ['Instance UID', item.uid],
              ['Type', item.type],
              ['Connection', item.connection],
              ['Connection type', item.connectionType],
              ['Health', item.health],
              ['Last reported', item.lastReported],
              ['Configuration', item.configStatus],
              ['Desired hash', item.desiredHash],
              ['Reported hash', item.reportedHash],
              ['Configuration report', item.lastConfigReport],
              ['Latest configuration failure', item.lastConfigFailure],
              ['Application', item.application],
              ['Host', item.host],
              ['Container', item.container],
            ].map(([label, value]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{value || '—'}</dd>
              </div>
            ))}
          </dl>
          {!demo && (
            <>
              <div>
                <Button variant="secondary" aria-expanded={showGroups} onClick={() => setShowGroups(!showGroups)}>
                  {showGroups ? 'Hide matching AgentGroups' : 'Show matching AgentGroups'}
                </Button>
              </div>
              {showGroups && <MatchingAgentGroups uid={uid} agent={agent} />}
            </>
          )}
        </>
      )}
    </Stack>
  );
}

interface GroupPage {
  items: Array<{ metadata: { name: string; uid: string } }>;
  metadata: { continue?: string };
}

function MatchingAgentGroups({ uid, agent }: { uid: string; agent: string }) {
  const [cursor, setCursor] = useState('');
  const base = resourceURL(uid, `agents/${encodeURIComponent(agent)}/agentgroups`);
  const result = useResource<GroupPage>(cursor ? `${base}?continue=${encodeURIComponent(cursor)}` : base);
  const page = result?.data;
  const next = page?.metadata.continue;
  return (
    <section aria-label="Matching AgentGroups">
      <h4>Matching AgentGroups</h4>
      <p>Matches are based on the Agent’s reported attributes and current group selectors.</p>
      {!result && <p role="status">Loading AgentGroup matches…</p>}
      {result?.error && (
        <Alert title="Unable to load matching AgentGroups" severity="error">
          {result.error}
        </Alert>
      )}
      {page?.items.length === 0 && <p>No matching AgentGroups on this page.</p>}
      {!!page?.items.length && (
        <ul>
          {page.items.map(({ metadata }) => (
            <li key={metadata.uid}>
              <LinkButton
                fill="text"
                href={appHref(`/configuration/agentgroups/${encodeURIComponent(metadata.name)}`, uid)}
              >
                {metadata.name}
              </LinkButton>
            </li>
          ))}
        </ul>
      )}
      <Stack gap={1} wrap="wrap">
        <Button variant="secondary" disabled={!cursor} onClick={() => setCursor('')}>
          First page
        </Button>
        <Button variant="secondary" disabled={!next} onClick={() => setCursor(next ?? '')}>
          Next page
        </Button>
      </Stack>
    </section>
  );
}
