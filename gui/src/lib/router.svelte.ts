// Hash router. The hashes are those of v0.6.0 plus /add, /pool/<ref>/conflicts, /pool/<ref>/activity/<part>,
// /pool/<ref>/versions?path=<file>, /notifications/<tab> and /updates:
// notifications, the tray and links in texts lead to them.
export type Way = 'create' | 'join';
export type PoolTab = 'devices' | 'conflicts' | 'activity' | 'versions' | 'settings';
/** The parts of the tab "Activity". */
export const PARTS = ['changes', 'pending', 'stats', 'events'] as const;
export type Part = (typeof PARTS)[number];
/** The tabs of "Messages". */
export const MESSAGE_TABS = ['now', 'earlier', 'channels'] as const;
export type MessagesTab = (typeof MESSAGE_TABS)[number];
export type Section = 'device' | 'updates' | 'traffic';

export type Route =
  | { name: 'overview' }
  | { name: 'add'; way?: Way }
  | { name: 'pool'; ref: string; tab: PoolTab; part?: Part; /** Of the tab "versions": the file to show there. */ path?: string }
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
    case 'updates':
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
  const [place = '', ...query] = hash.replace(/^#/, '').split('?'); // names in it are encoded, also a "?"
  const parts = place.split('/').filter(Boolean);
  try {
    if (query.length > 0) {
      const file = /^path=([^&]+)$/.exec(query.join('?'))?.[1];
      const at = parse(place);
      return file && at.name === 'pool' && at.tab === 'versions' ? { ...at, path: decodeURIComponent(file) } : { name: 'notfound' };
    }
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

/** The tab with the earlier versions of a pool; path: a file that is shown there with its history. */
export function versionsPath(ref: string, path = ''): string {
  return `/pool/${encodeURIComponent(ref)}/versions${path && `?path=${encodeURIComponent(path)}`}`;
}

/** visits counts the links to a file: the same one can be opened again. */
export const route: { current: Route; visits: number } = $state({ current: { name: 'overview' }, visits: 0 });

/**
 * Shows the page of the address. A link to a file says only where its tab begins, and the person goes on
 * from there. So the address loses the file, and the same link is a change of the address the next time.
 */
function arrive(): void {
  const at = parse(location.hash);
  if (at.name === 'pool' && at.path) {
    history.replaceState(history.state, '', href(versionsPath(at.ref)));
    route.visits++;
  }
  route.current = at;
}

export function navigate(path: string): void {
  location.hash = href(path);
}

/** For a click on a link: to the address that is open already it would change nothing, and the person has moved on from there. */
export function reopen(path: string): void {
  if (location.hash === href(path)) arrive();
}

if (typeof window !== 'undefined') {
  arrive();
  window.addEventListener('hashchange', arrive);
}
