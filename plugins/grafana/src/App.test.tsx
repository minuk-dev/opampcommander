import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { dataFrameToJSON, toDataFrame } from '@grafana/data';
import { of, Subject } from 'rxjs';
import { App } from './App';

const mockGetList = jest.fn();
const mockFetch = jest.fn();
const mockLocation = { pathname: '/a/minukdev-opampcommander-app', search: '' };
jest.mock('@grafana/runtime', () => ({
  PluginPage: ({ children }: React.PropsWithChildren) => <main>{children}</main>,
  getDataSourceSrv: () => ({ getList: mockGetList }),
  getBackendSrv: () => ({ fetch: mockFetch }),
  locationService: {
    getLocation: () => mockLocation,
    getHistory: () => ({
      listen: () => () => {},
      createHref: ({ pathname, search }: { pathname: string; search: string }) => pathname + '?' + search,
    }),
  },
}));

beforeEach(() => {
  jest.clearAllMocks();
  mockLocation.pathname = '/a/minukdev-opampcommander-app';
  mockLocation.search = '';
  mockGetList.mockReturnValue([{ uid: 'commander', name: 'Commander', jsonData: { namespace: 'default' } }]);
});

function result(names: string[], nextCursor = '') {
  const frame = toDataFrame({
    fields: [
      { name: 'Instance UID', values: names },
      { name: 'Name', values: names },
      { name: 'Connection', values: names.map(() => 'Connected') },
      { name: 'Health', values: names.map(() => 'Unknown') },
    ],
  });
  frame.meta = { custom: { nextCursor } };
  return { data: { results: { A: { frames: [dataFrameToJSON(frame)] } } } };
}

test('explains how to connect when no data source exists', () => {
  mockGetList.mockReturnValue([]);
  render(<App />);
  expect(screen.getByText('Connect Commander')).toBeInTheDocument();
  expect(mockFetch).not.toHaveBeenCalled();
});

test('directs the Compose demo to the local Kubernetes configuration workflow', () => {
  mockLocation.pathname += '/configuration';
  mockGetList.mockReturnValue([
    { uid: 'commander', name: 'Commander', jsonData: { namespace: 'default', demo: true } },
  ]);
  render(<App />);
  expect(screen.getByText('make grafana-kind-demo')).toBeInTheDocument();
  expect(mockFetch).not.toHaveBeenCalled();
});

test('loads real frames and passes only the returned pagination cursor', async () => {
  mockFetch.mockReturnValueOnce(of(result(['collector-a'], 'page-2'))).mockReturnValueOnce(of(result(['collector-b'])));
  render(<App />);
  expect(await screen.findByRole('region', { name: 'Agent table' })).toBeInTheDocument();
  expect(screen.getAllByText('collector-a')).toHaveLength(2);
  fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
  await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(2));
  expect(mockFetch.mock.calls[1][0].data.queries[0]).toMatchObject({
    cursor: 'page-2',
    datasource: { uid: 'commander' },
  });
  expect(screen.queryAllByText('collector-a')).toHaveLength(0);
  expect(screen.getAllByText('collector-b')).toHaveLength(2);
});

test('clears previous rows while refreshing and displays access failures', async () => {
  const refresh = new Subject();
  mockFetch.mockReturnValueOnce(of(result(['collector-a']))).mockReturnValueOnce(refresh);
  render(<App />);
  await screen.findByRole('region', { name: 'Agent table' });
  fireEvent.click(screen.getByRole('button', { name: 'Refresh' }));
  expect(screen.queryByRole('region', { name: 'Agent table' })).not.toBeInTheDocument();
  act(() => refresh.error({ data: { results: { A: { error: 'Token expired' } } } }));
  expect(await screen.findByText('Token expired')).toBeInTheDocument();
  expect(screen.queryByText('No agents found')).not.toBeInTheDocument();
});

test('distinguishes an authorized empty fleet from an error', async () => {
  mockFetch.mockReturnValue(of(result([])));
  render(<App />);
  expect(await screen.findByText('No agents found')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();
});

test('loads a deep linked Agent from the requested data source', async () => {
  mockLocation.pathname += '/agents/2d991ea6-df99-42c2-88d0-48f8652d35e5';
  mockLocation.search = '?source=commander';
  mockFetch.mockReturnValue(
    of({
      data: {
        name: 'collector-a',
        uid: '2d991ea6-df99-42c2-88d0-48f8652d35e5',
        connection: 'Disconnected',
        configStatus: 'RolledBack',
        desiredHash: 'desired',
        reportedHash: 'older',
      },
    })
  );
  render(<App />);
  expect(await screen.findByRole('heading', { name: 'collector-a' })).toBeInTheDocument();
  expect(screen.getByText('RolledBack')).toBeInTheDocument();
  expect(screen.getByText(/may be stale/)).toBeInTheDocument();
  expect(mockFetch).toHaveBeenCalledWith(
    expect.objectContaining({
      url: '/api/datasources/uid/commander/resources/agents/2d991ea6-df99-42c2-88d0-48f8652d35e5',
    })
  );
});

test('shows stale controller conditions and hides writes by default', async () => {
  mockLocation.pathname += '/configuration/agentgroups/collectors';
  mockFetch.mockReturnValue(
    of({
      data: {
        metadata: { name: 'collectors', namespace: 'default', generation: 4 },
        status: { conditions: [{ type: 'Ready', status: 'True', observedGeneration: 3 }] },
      },
    })
  );
  render(<App />);
  expect(await screen.findByText('Generation 4 · Current status unavailable')).toBeInTheDocument();
  expect(screen.getByText('Ready True · Generation 3')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Edit spec' })).not.toBeInTheDocument();
});
