import { useEffect, useState } from 'react';
import { getBackendSrv } from '@grafana/runtime';

export function useResource<T>(url: string, revision = 0) {
  const [result, setResult] = useState<{ url: string; revision: number; data?: T; error?: string }>();
  useEffect(() => {
    const subscription = getBackendSrv()
      .fetch<T>({ url, showErrorAlert: false, headers: { 'X-Cache-Skip': 'true' } })
      .subscribe({
        next: ({ data }) => setResult({ url, revision, data }),
        error: (error) => setResult({ url, revision, error: resourceError(error) }),
      });
    return () => subscription.unsubscribe();
  }, [url, revision]);
  return result?.url === url && result.revision === revision ? result : undefined;
}

export function resourceError(error: unknown) {
  const failure = error as { data?: { message?: unknown } } | undefined;
  const message = failure?.data?.message;
  return typeof message === 'string' && message
    ? message
    : 'The request failed. Check the data source and your Kubernetes permissions.';
}
