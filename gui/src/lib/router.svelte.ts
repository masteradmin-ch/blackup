// Hash router. The hashes are those of v0.6.0 plus /add, /pool/<ref>/conflicts, /pool/<ref>/activity/<part> and
// /notifications/<tab>:
// notifications, the tray and links in texts lead to them.
export type Way = 'create' | 'join';
export type PoolTab = 'devices' | 'conflicts' | 'activity' | 'versions' | 'settings';
/** The parts of the tab "Activity". */
export const PARTS = ['changes', 'pending', 'stats', 'events'] as const;
export type Part = (typeof PARTS)[number];
/** The tabs of "Messages". */
export const MESSAGE_TABS = ['now', 'earlier', 'channels'] as const;
export type MessagesTab = (typeof MESSAGE_TABS)[number];
export type Section = 'device' | 'traffic';

export type Route =
  | { name: 'overview' }
  | { name: 'add'; way?: Way }
  | { name: 'pool'; ref: string; tab: PoolTab; part?: Part }
  | { name: 'invite'; ref: string }
  | { name: 'hub' }
  | { name: 'messages'; tab: MessagesTab }
  | { name: 'settings'; section?: Section }
  | { name: 'notfound' };

function page(name: string): Route {
  switch (name) {
    case 'add': return { name: 'add' };
    case 'create':
    case 'join': return { name: 'add', way: name };
    case 'backup': return { name: 'hub' };
    case 'notifications': return { name: 'messages', tab: 'now' };
    case 'settings': return { name: 'settings' };
    case 'device':
    case 'traffic': return { name: 'settings', section: name };
    default: return { name: 'notfound' };
  }
}

function poolPage(ref: string, sub: string | undefined): Route {
  switch (sub) {
    case undefined: return { name: 'pool', ref, tab: 'devices' };
    case 'conflicts':
    case 'activity':
    case 'versions':
    case 'settings': return { name: 'pool', ref, tab: sub };
    case 'invite': return { name: 'invite', ref };
    default: return { name: 'notfound' };
  }
}

export function parse(hash: string): Route {
  const parts = hash.replace(/^#/, '').split('/').filter(Boolean);
  try {
    const [first, ref, sub, ...rest] = parts.map(decodeURIComponent);
    if (first === undefined) return { name: 'overview' };
    if (ref === undefined) return page(first);
    if (first === 'pool' && rest.length === 0) return poolPage(ref, sub);
    const tab = MESSAGE_TABS.find((x) => x !== 'now' && x === ref);
    if (first === 'notifications' && tab && sub === undefined) return { name: 'messages', tab };
    const part = PARTS.find((p) => p === rest[0]);
    if (first === 'pool' && sub === 'activity' && part && rest.length === 1) return { name: 'pool', ref, tab: 'activity', part };
  } catch {
    // malformed escape
  }
  return { name: 'notfound' };
}

export function href(path: string): string {
  return `#${path}`;
}

export const route: { current: Route } = $state({ current: parse(typeof location === 'undefined' ? '' : location.hash) });

export function navigate(path: string): void {
  location.hash = href(path);
}

if (typeof window !== 'undefined') {
  window.addEventListener('hashchange', () => {
    route.current = parse(location.hash);
  });
}
