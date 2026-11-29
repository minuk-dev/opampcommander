import React, { useState } from 'react';
import { getBackendSrv } from '@grafana/runtime';
import { Alert, Button, Combobox, ConfirmModal, Field, Input, LinkButton, Stack, TextArea } from '@grafana/ui';
import { appHref, openApp, resourceURL } from './navigation';
import { resourceError, useResource } from './useResource';

const collections = [
  { value: 'agentgroups', label: 'AgentGroups' },
  { value: 'remoteconfigs', label: 'Remote configs' },
  { value: 'remoteconfigschemas', label: 'Remote config schemas' },
  { value: 'endpoints', label: 'Endpoints' },
  { value: 'agentpackages', label: 'Agent packages' },
];

interface Resource {
  metadata: { name: string; namespace: string; uid: string; resourceVersion: string; generation: number };
  spec?: Record<string, unknown>;
  status: {
    observedInputsHash?: string;
    conditions?: Array<{ type: string; status: string; reason?: string; observedGeneration?: number }>;
  };
}

interface Page {
  items: Resource[];
  metadata: { continue?: string };
}

export function Configuration({
  uid,
  resource,
  name,
  allowWrites,
}: {
  uid: string;
  resource?: string;
  name?: string;
  allowWrites: boolean;
}) {
  const collection = collections.find((entry) => entry.value === resource) ?? collections[0];
  const path = `/configuration/${collection.value}`;
  return (
    <>
      <Field label="Resource type">
        <Combobox
          id="configuration-kind"
          options={collections}
          value={collection.value}
          onChange={(option) => openApp(`/configuration/${option.value}`, uid)}
        />
      </Field>
      {name && resource === collection.value ? (
        <ResourceDetail
          key={path + name}
          uid={uid}
          collection={collection.value}
          name={name}
          allowWrites={allowWrites}
        />
      ) : (
        <ResourceList key={path} uid={uid} collection={collection.value} allowWrites={allowWrites} />
      )}
    </>
  );
}

function ResourceList({ uid, collection, allowWrites }: { uid: string; collection: string; allowWrites: boolean }) {
  const [cursor, setCursor] = useState('');
  const [revision, setRevision] = useState(0);
  const [create, setCreate] = useState(false);
  const base = resourceURL(uid, `config/${collection}`);
  const result = useResource<Page>(cursor ? `${base}?continue=${encodeURIComponent(cursor)}` : base, revision);
  const page = result?.data;
  return (
    <Stack direction="column" gap={2}>
      <Stack gap={1} wrap="wrap">
        <Button variant="secondary" icon="sync" onClick={() => setRevision(revision + 1)}>
          Refresh
        </Button>
        {allowWrites && (
          <Button variant="secondary" icon="plus" onClick={() => setCreate(!create)}>
            {create ? 'Cancel creation' : 'Create resource'}
          </Button>
        )}
      </Stack>
      {create && (
        <ResourceEditor
          url={base}
          onSave={(name) => openApp(`/configuration/${collection}/${encodeURIComponent(name)}`, uid)}
        />
      )}
      {!result && <p role="status">Loading configuration…</p>}
      {result?.error && (
        <Alert title="Unable to load configuration" severity="error">
          {result.error}
        </Alert>
      )}
      {page?.items.length === 0 && <p>No resources on this page.</p>}
      {!!page?.items.length && (
        <ul>
          {page.items.map((item) => (
            <li key={item.metadata.uid}>
              <LinkButton
                fill="text"
                href={appHref(`/configuration/${collection}/${encodeURIComponent(item.metadata.name)}`, uid)}
              >
                {item.metadata.name}
              </LinkButton>
              <span>Generation {item.metadata.generation}</span>
            </li>
          ))}
        </ul>
      )}
      <Stack gap={1} wrap="wrap">
        <Button variant="secondary" disabled={!cursor} onClick={() => setCursor('')}>
          First page
        </Button>
        <Button
          variant="secondary"
          disabled={!page?.metadata.continue}
          onClick={() => setCursor(page?.metadata.continue ?? '')}
        >
          Next page
        </Button>
      </Stack>
    </Stack>
  );
}

function conditionSummary(item: Resource) {
  const conditions = item.status.conditions ?? [];
  const current = conditions.filter((condition) => condition.observedGeneration === item.metadata.generation);
  return current.length
    ? current.map(({ type, status }) => `${type} ${status}`).join(', ')
    : 'Current status unavailable';
}

function ResourceDetail({
  uid,
  collection,
  name,
  allowWrites,
}: {
  uid: string;
  collection: string;
  name: string;
  allowWrites: boolean;
}) {
  const url = resourceURL(uid, `config/${collection}/${encodeURIComponent(name)}`);
  const [revision, setRevision] = useState(0);
  const [editing, setEditing] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const result = useResource<Resource>(url, revision);
  const item = result?.data;

  async function remove() {
    if (!item) {
      return;
    }
    setError('');
    try {
      const { uid: objectUID, resourceVersion } = item.metadata;
      await getBackendSrv()
        .fetch({ url, method: 'DELETE', data: { uid: objectUID, resourceVersion }, showErrorAlert: false })
        .forEach(() => {});
      openApp(`/configuration/${collection}`, uid);
    } catch (failure) {
      setError(resourceError(failure));
    } finally {
      setConfirm(false);
    }
  }

  return (
    <Stack direction="column" gap={2}>
      <div>
        <LinkButton href={appHref(`/configuration/${collection}`, uid)} variant="secondary" icon="arrow-left">
          Back to resources
        </LinkButton>
      </div>
      {!result && <p role="status">Loading resource…</p>}
      {result?.error && (
        <Alert title="Unable to load resource" severity="error">
          {result.error}
        </Alert>
      )}
      {error && (
        <Alert title="Delete failed" severity="error">
          {error}
        </Alert>
      )}
      {notice && <Alert title={notice} severity="success" />}
      {item && (
        <>
          <h3>{item.metadata.name}</h3>
          <p>
            Generation {item.metadata.generation} · {conditionSummary(item)}
          </p>
          {item.status.observedInputsHash && (
            <p style={{ overflowWrap: 'anywhere' }}>Controller-observed input hash {item.status.observedInputsHash}</p>
          )}
          {!!item.status.conditions?.length && (
            <ul aria-label="Kubernetes conditions">
              {item.status.conditions.map((condition) => (
                <li key={condition.type}>
                  {condition.type} {condition.status}
                  {condition.reason ? ` · ${condition.reason}` : ''}
                  {condition.observedGeneration !== item.metadata.generation &&
                    ` · ${condition.observedGeneration ? `Generation ${condition.observedGeneration}` : 'Generation unknown'}`}
                </li>
              ))}
            </ul>
          )}
          <Stack gap={1} wrap="wrap">
            <Button
              variant="secondary"
              icon="sync"
              onClick={() => {
                setEditing(false);
                setRevision(revision + 1);
              }}
            >
              Refresh
            </Button>
            {allowWrites && (
              <>
                <Button variant="secondary" icon="pen" onClick={() => setEditing(!editing)}>
                  {editing ? 'Cancel edit' : 'Edit spec'}
                </Button>
                <Button variant="destructive" icon="trash-alt" onClick={() => setConfirm(true)}>
                  Delete
                </Button>
              </>
            )}
          </Stack>
          {editing ? (
            <ResourceEditor
              url={url}
              item={item}
              onSave={() => {
                setEditing(false);
                setRevision(revision + 1);
                setNotice('Kubernetes updated the spec');
              }}
            />
          ) : (
            <details>
              <summary>Declared spec</summary>
              <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                {JSON.stringify(item.spec ?? {}, null, 2)}
              </pre>
            </details>
          )}
          <ConfirmModal
            isOpen={confirm}
            title="Delete Kubernetes resource"
            body={`Delete ${item.metadata.namespace}/${item.metadata.name}?`}
            confirmText="Delete"
            confirmVariant="destructive"
            onConfirm={remove}
            onDismiss={() => setConfirm(false)}
          />
        </>
      )}
    </Stack>
  );
}

function ResourceEditor({ url, item, onSave }: { url: string; item?: Resource; onSave: (name: string) => void }) {
  const [name, setName] = useState(item?.metadata.name ?? '');
  const [spec, setSpec] = useState(JSON.stringify(item?.spec ?? {}, null, 2));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function save(event: React.SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    let parsed: unknown;
    try {
      parsed = JSON.parse(spec);
    } catch {
      setError('Enter a valid JSON object for the spec.');
      return;
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      setError('Enter a valid JSON object for the spec.');
      return;
    }
    setBusy(true);
    try {
      await getBackendSrv()
        .fetch({
          url,
          method: item ? 'PATCH' : 'POST',
          data: { name, spec: parsed, resourceVersion: item?.metadata.resourceVersion },
          showErrorAlert: false,
        })
        .forEach(() => {});
      onSave(name);
    } catch (failure) {
      setError(resourceError(failure));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={save}>
      <Stack direction="column" gap={1}>
        {error && (
          <Alert title="Unable to save resource" severity="error">
            {error}
          </Alert>
        )}
        {!item && (
          <Field label="Name">
            <Input id="resource-name" value={name} onChange={(event) => setName(event.currentTarget.value)} required />
          </Field>
        )}
        <Field label="Spec (JSON)">
          <TextArea
            id="resource-spec"
            rows={10}
            value={spec}
            onChange={(event) => setSpec(event.currentTarget.value)}
          />
        </Field>
        <div>
          <Button type="submit" disabled={busy}>
            {item ? 'Save spec' : 'Create'}
          </Button>
        </div>
      </Stack>
    </form>
  );
}
