import type { ApiError } from '../api';
import { connection } from './connection.svelte';
import { latestLoader } from './latestLoader.svelte';

export interface TopicStore<T> {
  readonly value: T | null;
  readonly error: ApiError | null;
  readonly loading: boolean;
  reload(): Promise<void>;
  dispose(): void;
}

interface Entry { topics: () => string[]; reload: () => Promise<void>; stop: () => void }
const registry = new Set<Entry>();

export const RETRY_MS = 2000;
export const RETRY_MAX_MS = 60_000;

export interface TopicOptions {
  /** A failed load is repeated by itself, because events come only when something changes. */
  retry?: boolean;
  /** For an expensive load: what is due while the window is hidden is loaded when it shows again. */
  whenVisible?: boolean;
}

/** Asked again without news, blackup would answer the same. */
const FINAL: ApiError['kind'][] = ['not_found', 'usage'];

/**
 * A value loaded from the daemon that reloads whenever one of its watch
 * topics changes (or on a new daemon boot). The newest request wins.
 */
export function topicStore<T>(topic: string | string[] | (() => string[]), load: () => Promise<T>, opts: TopicOptions = {}): TopicStore<T> {
  const loader = latestLoader(load);
  let timer: ReturnType<typeof setTimeout> | undefined;
  let failures = 0;
  let stopped = false;
  let waiting = false;

  async function attempt(): Promise<void> {
    clearTimeout(timer);
    waiting = false;
    await loader.reload();
    if (!opts.retry || stopped || loader.loading) return; // loading: a newer request decides
    clearTimeout(timer);
    if (!loader.error || FINAL.includes(loader.error.kind)) {
      failures = 0;
      return;
    }
    // without a connection nothing to repeat: the next one reloads everything
    timer = setTimeout(() => {
      if (connection.state === 'up') void ifVisible(attempt);
    }, Math.min(RETRY_MS * 2 ** failures++, RETRY_MAX_MS));
  }
  async function ifVisible(what: () => Promise<void>): Promise<void> {
    if (opts.whenVisible && document.visibilityState === 'hidden') waiting = true;
    else await what();
  }
  const onshow = () => {
    if (waiting && document.visibilityState !== 'hidden' && connection.state === 'up') void reload();
  };
  /** Something happened, or someone asked: if this fails too, the next try comes soon again. */
  function reload(): Promise<void> {
    failures = 0;
    return attempt();
  }
  const stop = () => {
    stopped = true;
    clearTimeout(timer);
    document.removeEventListener('visibilitychange', onshow);
  };
  const topics = typeof topic === 'function' ? topic : () => (Array.isArray(topic) ? topic : [topic]);
  const entry: Entry = { topics, reload: () => ifVisible(reload), stop };
  registry.add(entry);
  if (opts.whenVisible) document.addEventListener('visibilitychange', onshow);
  if (connection.state === 'up') void reload();
  return {
    get value() { return loader.value; },
    get error() { return loader.error; },
    get loading() { return loader.loading; },
    reload,
    dispose: () => {
      stop();
      registry.delete(entry);
    },
  };
}

const shared = new Map<string, { store: TopicStore<unknown>; users: number }>();

/**
 * One store per set of topics, shared by every caller (reference counted): the desktop
 * glue and the Notifications view watch the same alarms, so a reload costs one
 * request, not one per holder. The first holder's `load` and `opts` win. `dispose` of the
 * last holder disposes the store. key: tells two values of the same topics apart.
 */
export function sharedTopicStore<T>(topic: string | string[], load: () => Promise<T>, opts: TopicOptions & { key?: string } = {}): TopicStore<T> {
  const key = opts.key ?? String(topic);
  let entry = shared.get(key);
  if (!entry) {
    entry = { store: topicStore(topic, load, opts) as TopicStore<unknown>, users: 0 };
    shared.set(key, entry);
  }
  entry.users++;
  const mine = entry;
  let released = false;
  const store = mine.store as TopicStore<T>;
  return {
    get value() { return store.value; },
    get error() { return store.error; },
    get loading() { return store.loading; },
    reload: store.reload,
    dispose: () => {
      if (released) return;
      released = true;
      if (--mine.users === 0) {
        store.dispose();
        if (shared.get(key) === mine) shared.delete(key);
      }
    },
  };
}

export async function reloadTopics(topics: string[] | 'all'): Promise<void> {
  const due = [...registry].filter((e) => topics === 'all' || e.topics().some((t) => topics.includes(t)));
  await Promise.all(due.map((e) => e.reload()));
}

export function _resetTopicsForTests(): void {
  for (const e of registry) e.stop();
  registry.clear();
  shared.clear();
}
