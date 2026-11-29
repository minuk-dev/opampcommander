import React, { useEffect, useState } from 'react';
import { css } from '@emotion/css';
import { DataFrame, DataFrameJSON, dataFrameFromJSON } from '@grafana/data';
import { getBackendSrv } from '@grafana/runtime';
import { Alert, Button, Checkbox, Field, Input, LinkButton, useStyles2 } from '@grafana/ui';
import { appHref } from './navigation';

const pluginId = 'minukdev-opampcommander-datasource';
interface QueryResult {
  results: { A: { frames?: DataFrameJSON[]; error?: string } };
}

export function Fleet({ uid }: { uid: string }) {
  const [cursor, setCursor] = useState('');
  const [draft, setDraft] = useState('');
  const [search, setSearch] = useState('');
  const [connected, setConnected] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [frame, setFrame] = useState<DataFrame>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const styles = useStyles2((theme) => ({
    controls: css({
      display: 'flex',
      gap: theme.spacing(2),
      alignItems: 'end',
      flexWrap: 'wrap',
      marginBottom: theme.spacing(2),
    }),
    cards: css({ display: 'flex', flexWrap: 'wrap', gap: theme.spacing(2), margin: `${theme.spacing(2)} 0` }),
    card: css({
      padding: theme.spacing(2),
      border: `1px solid ${theme.colors.border.weak}`,
      borderRadius: theme.shape.radius.default,
      minWidth: 130,
    }),
    scroll: css({ maxWidth: '100%', overflowX: 'auto', marginBottom: theme.spacing(2) }),
    table: css({
      width: '100%',
      borderCollapse: 'collapse',
      '& th, & td': {
        padding: theme.spacing(1.5),
        textAlign: 'left',
        borderBottom: `1px solid ${theme.colors.border.weak}`,
        whiteSpace: 'nowrap',
      },
    }),
  }));

  const reload = (nextCursor = cursor) => {
    setFrame(undefined);
    setError('');
    setLoading(true);
    setCursor(nextCursor);
    setRefresh((value) => value + 1);
  };

  useEffect(() => {
    const subscription = getBackendSrv()
      .fetch<QueryResult>({
        url: '/api/ds/query',
        method: 'POST',
        headers: { 'X-Cache-Skip': 'true' },
        data: {
          from: '0',
          to: '1',
          queries: [{ refId: 'A', datasource: { uid, type: pluginId }, queryType: 'fleet', cursor, search, connected }],
        },
      })
      .subscribe({
        next: ({ data }) => {
          const result = data.results?.A;
          if (result?.error) {
            setError(result.error);
          } else if (result?.frames?.[0]) {
            setFrame(dataFrameFromJSON(result.frames[0]));
          } else {
            setError('Commander returned no fleet frame.');
          }
          setLoading(false);
        },
        error: (failure) => {
          setError(
            failure?.data?.results?.A?.error ||
              'Fleet request failed. Check the data source connection and upstream access.'
          );
          setLoading(false);
        },
      });
    return () => subscription.unsubscribe();
  }, [uid, cursor, refresh, search, connected]);

  const nextCursor = typeof frame?.meta?.custom?.nextCursor === 'string' ? frame.meta.custom.nextCursor : '';
  const columns = [
    'Name',
    'Connection',
    'Health',
    'Configuration',
    'Last reported',
    'Type',
    'Instance UID',
    'Application',
    'Host',
    'Container',
  ]
    .map((name) => frame?.fields.find((field) => field.name === name))
    .filter((field) => field !== undefined);
  const values = (field: string) => frame?.fields.find((item) => item.name === field)?.values ?? [];
  const count = (field: string, value: string) => values(field).filter((item) => item === value).length;

  return (
    <>
      <form
        className={styles.controls}
        onSubmit={(event) => {
          event.preventDefault();
          setSearch(draft.trim());
          reload('');
        }}
      >
        <Field label="Agent UID">
          <Input
            id="fleet-search"
            value={draft}
            maxLength={64}
            onChange={(event) => setDraft(event.currentTarget.value)}
          />
        </Field>
        <Button type="submit" icon="search">
          Search
        </Button>
        <Button type="button" icon="sync" disabled={loading} onClick={() => reload()}>
          Refresh
        </Button>
        <Checkbox
          label="Connected only"
          value={connected}
          onChange={(event) => {
            setConnected(event.currentTarget.checked);
            reload('');
          }}
        />
      </form>
      {loading && <p role="status">Loading fleet…</p>}
      {error && (
        <Alert title="Unable to load fleet" severity="error">
          {error}
        </Alert>
      )}
      {frame && (
        <>
          <div className={styles.cards} aria-label="Current page summary">
            <div className={styles.card}>
              Agents on this page
              <br />
              <strong>{frame.length}</strong>
            </div>
            <div className={styles.card}>
              Connected
              <br />
              <strong>{count('Connection', 'Connected')}</strong>
            </div>
            <div className={styles.card}>
              Unhealthy
              <br />
              <strong>{count('Health', 'Unhealthy')}</strong>
            </div>
          </div>
          {frame.length === 0 ? (
            <Alert title="No agents found" severity="info">
              No agents were returned for this namespace.
            </Alert>
          ) : (
            <div className={styles.scroll} tabIndex={0} role="region" aria-label="Agent table">
              <table className={styles.table}>
                <thead>
                  <tr>
                    {columns.map((field) => (
                      <th scope="col" key={field.name}>
                        {field.name}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {Array.from({ length: frame.length }, (_, row) => (
                    <tr key={String(values('Instance UID')[row])}>
                      {columns.map((field) => (
                        <td key={field.name}>
                          {field.name === 'Name' ? (
                            <LinkButton
                              fill="text"
                              href={appHref(`/agents/${encodeURIComponent(String(values('Instance UID')[row]))}`, uid)}
                            >
                              {String(field.values[row] || '—')}
                            </LinkButton>
                          ) : (
                            String(field.values[row] || '—')
                          )}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <p>
            Up to 100 agents per page. Health is the last reported health; disconnected agents may have an older report.
          </p>
        </>
      )}
      <div className={styles.controls}>
        <Button variant="secondary" disabled={!cursor || loading} onClick={() => reload('')}>
          First page
        </Button>
        <Button variant="secondary" disabled={!nextCursor || loading} onClick={() => reload(nextCursor)}>
          Next page
        </Button>
      </div>
    </>
  );
}
