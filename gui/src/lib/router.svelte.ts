// Hash router: "#/pool/<encoded ref>/invite". Stage-2 tasks add routes here.
export type Route =
  | { name: 'overview' }
  | { name: 'create' }
  | { name: 'join' }
  | { name: 'pool'; ref: string }
  | { name: 'invite'; ref: string }
  | { name: 'pool-settings'; ref: string }
  | { name: 'pool-activity'; ref: string }
  | { name: 'pool-versions'; ref: string }
  | { name: 'traffic' }
  | { name: 'backup' }
  | { name: 'notifications' }
  | { name: 'device' }
  | { name: 'settings' }
  | { name: 'notfound' };

export function parse(hash: string): Route {
  const path = hash.replace(/^#/, '') || '/';
  const parts = path.split('/').filter(Boolean);
  try {
    const seg = parts.map(decodeURIComponent);
    if (seg.length === 0) return { name: 'overview' };
    if (seg.length === 1 && seg[0] === 'create') return { name: 'create' };
    if (seg.length === 1 && seg[0] === 'join') return { name: 'join' };
    if (seg.length === 2 && seg[0] === 'pool') return { name: 'pool', ref: seg[1]! };
    if (seg.length === 3 && seg[0] === 'pool' && seg[2] === 'invite') return { name: 'invite', ref: seg[1]! };
    if (seg.length === 1 && seg[0] === 'traffic') return { name: 'traffic' };
    if (seg.length === 1 && seg[0] === 'backup') return { name: 'backup' };
    if (seg.length === 1 && seg[0] === 'notifications') return { name: 'notifications' };
    if (seg.length === 1 && seg[0] === 'device') return { name: 'device' };
    if (seg.length === 1 && seg[0] === 'settings') return { name: 'settings' };
    if (seg.length === 3 && seg[0] === 'pool' && seg[2] === 'activity') return { name: 'pool-activity', ref: seg[1]! };
    if (seg.length === 3 && seg[0] === 'pool' && seg[2] === 'settings') return { name: 'pool-settings', ref: seg[1]! };
    if (seg.length === 3 && seg[0] === 'pool' && seg[2] === 'versions') return { name: 'pool-versions', ref: seg[1]! };
  } catch {
    // malformed escape
  }
  return { name: 'notfound' };
}

export function href(path: string): string {
  return `#${path}`;
}

export const route = $state({ current: parse(typeof location === 'undefined' ? '' : location.hash) });

export function navigate(path: string): void {
  location.hash = href(path);
}

if (typeof window !== 'undefined') {
  window.addEventListener('hashchange', () => {
    route.current = parse(location.hash);
  });
}
