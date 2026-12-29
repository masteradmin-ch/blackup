import type { ApiError } from '../api';
import { connection } from './connection.svelte';

/**
 * Whether what a store holds is known to be so now: connected, and not an answer
 * from before the connection was lost. A list may be shown without it, that there is
 * nothing may not. A regular refresh does not change it. Call it while a component is set up.
 */
export function currentOf(store: () => { value: unknown; error: ApiError | null } | null): () => boolean {
  let before = $state.raw<unknown>(null);
  $effect.pre(() => {
    if (connection.state !== 'up') before = store()?.value ?? null;
  });
  const yes = $derived.by(() => {
    const s = store();
    return connection.state === 'up' && !!s && !s.error && !!s.value && s.value !== before;
  });
  return () => yes;
}
