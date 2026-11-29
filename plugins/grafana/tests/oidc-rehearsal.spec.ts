import { test, expect } from '@grafana/plugin-e2e';

const allowed = process.env.COMMANDER_OIDC_ALLOWED_STATE;
const denied = process.env.COMMANDER_OIDC_DENIED_STATE;

test.skip(!allowed && !denied, 'Requires the two OIDC rehearsal sessions and a UID-scoped Commander deployment.');

function rehearsal() {
  const source = process.env.COMMANDER_OIDC_DATASOURCE_UID;
  const agent = process.env.COMMANDER_OIDC_AGENT_UID;
  const group = process.env.COMMANDER_OIDC_AGENTGROUP;
  if (!allowed || !denied || !source || !agent || !group) {
    throw new Error('Set both OIDC session files, the data source UID, and known Agent and AgentGroup identities.');
  }
  return {
    source,
    agent,
    group,
    resources: `/api/datasources/uid/${encodeURIComponent(source)}/resources`,
    headers: { 'X-Cache-Skip': 'true' },
    query: {
      from: '0',
      to: '1',
      queries: [
        {
          refId: 'A',
          queryType: 'fleet',
          search: agent,
          datasource: { uid: source, type: 'minukdev-opampcommander-datasource' },
        },
      ],
    },
  };
}

test.describe('with namespace RBAC', () => {
  test.use({ storageState: allowed });

  test('OIDC user can read the Fleet, Agent and AgentGroup', async ({ page }) => {
    const { agent, group, resources, headers, query } = rehearsal();
    const fleet = await page.request.post('/api/ds/query', { data: query, headers });
    expect(fleet.ok()).toBe(true);
    const { results } = await fleet.json();
    const frames = results?.A?.frames;
    expect(frames).toHaveLength(1);
    expect(frames[0].data.values[0]).toContain(agent);

    const detail = await page.request.get(`${resources}/agents/${encodeURIComponent(agent)}`, { headers });
    expect(detail.status()).toBe(200);
    expect(await detail.json()).toMatchObject({ uid: agent });

    const config = await page.request.get(`${resources}/config/agentgroups/${encodeURIComponent(group)}`, { headers });
    expect(config.status()).toBe(200);
    expect(await config.json()).toMatchObject({ metadata: { name: group } });
  });
});

test.describe('without namespace RBAC', () => {
  test.use({ storageState: denied });

  test('OIDC user is denied the same Fleet, Agent and AgentGroup', async ({ page }) => {
    const { agent, group, resources, headers, query } = rehearsal();
    const fleet = await page.request.post('/api/ds/query', { data: query, headers });
    const { results } = await fleet.json();
    expect(results?.A?.status).toBe(403);
    expect(results?.A?.frames ?? []).toHaveLength(0);

    const detail = await page.request.get(`${resources}/agents/${encodeURIComponent(agent)}`, { headers });
    expect(detail.status()).toBe(403);
    const config = await page.request.get(`${resources}/config/agentgroups/${encodeURIComponent(group)}`, { headers });
    expect(config.status()).toBe(403);
  });
});
