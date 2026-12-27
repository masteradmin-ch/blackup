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

interface Entry { topics: string[]; reload: () => Promise<void> }
const registry = new Set<Entry>();

/**
 * A value loaded from the daemon that reloads whenever one of its watch
 * topics changes (or on a new daemon boot). The newest request wins.
 */
export function topicStore<T>(topic: string | string[], load: () => Promise<T>): TopicStore<T> {
  const loader = latestLoader(load);
  const entry: Entry = { topics: Array.isArray(topic) ? topic : [topic], reload: loader.reload };
  registry.add(entry);
  if (connection.state === 'up') void loader.reload();
  return {
    get value() { return loader.value; },
    get error() { return loader.error; },
    get loading() { return loader.loading; },
    reload: loader.reload,
    dispose: () => { registry.delete(entry); },
  };
}

const shared = new Map<string, { store: TopicStore<unknown>; users: number }>();

/**
 * One store per topic, shared by every caller (reference counted): the desktop
 * glue and the Notifications view watch the same alarms, so a reload costs one
 * request, not one per holder. The first holder's `load` wins. `dispose` of the
 * last holder disposes the store.
 */
export function sharedTopicStore<T>(topic: string, load: () => Promise<T>): TopicStore<T> {
  const key = topic;
  let entry = shared.get(key);
  if (!entry) {
    entry = { store: topicStore(topic, load) as TopicStore<unknown>, users: 0 };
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
  const due = [...registry].filter((e) => topics === 'all' || e.topics.some((t) => topics.includes(t)));
  await Promise.all(due.map((e) => e.reload()));
}

export function _resetTopicsForTests(): void {
  registry.clear();
  shared.clear();
}
