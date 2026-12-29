import type { ApiError } from '../api';
import { connection } from './connection.svelte';
import { latestLoader } from './latestLoader.svelte';

export const HUB_REFRESH_MS = 5 * 60_000;

export interface HubStore<T> {
  readonly value: T | null;
  readonly error: ApiError | null;
  readonly loading: boolean;
  reload(): Promise<void>;
  /** Views call it on destroy: `$effect(() => () => store.dispose())`. */
  dispose(): void;
}

/**
 * Data from the hub: loads at once (unless autoload is false) and every 5 min while the window is
 * visible and blackup runs: without it every answer is an error that says nothing about the hub.
 */
export function hubStore<T>(load: () => Promise<T>, opts: { refreshMs?: number; autoload?: boolean } = {}): HubStore<T> {
  const loader = latestLoader(load);
  const timer = setInterval(() => {
    if (document.visibilityState === 'visible' && connection.state === 'up') void loader.reload();
  }, opts.refreshMs ?? HUB_REFRESH_MS);
  if (opts.autoload !== false) void loader.reload();
  return {
    get value() { return loader.value; },
    get error() { return loader.error; },
    get loading() { return loader.loading; },
    reload: loader.reload,
    dispose: () => clearInterval(timer),
  };
}
