import { locationService } from '@grafana/runtime';

export const appPath = '/a/minukdev-opampcommander-app';

function appLocation(path: string, uid?: string) {
  const search = new URLSearchParams();
  if (uid) {
    search.set('source', uid);
  }
  return { pathname: appPath + path, search: search.toString() };
}

export function appHref(path: string, uid?: string) {
  return locationService.getHistory().createHref(appLocation(path, uid));
}

export function openApp(path: string, uid: string) {
  locationService.push(appLocation(path, uid));
}

export function resourceURL(uid: string, path: string) {
  return `/api/datasources/uid/${encodeURIComponent(uid)}/resources/${path}`;
}
