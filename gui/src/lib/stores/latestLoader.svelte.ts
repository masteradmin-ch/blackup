// Private helper of topicStore and hubStore: a reactive value whose newest
// request wins, so a slow older answer never overwrites a newer one.
import { ApiError, toApiError } from '../api';

export function latestLoader<T>(load: () => Promise<T>) {
  const s = $state({ value: null as T | null, error: null as ApiError | null, loading: false });
  let seq = 0;
  async function reload(): Promise<void> {
    const mine = ++seq;
    s.loading = true;
    try {
      const v = await load();
      if (mine === seq) {
        s.value = v;
        s.error = null;
      }
    } catch (e) {
      if (mine === seq) s.error = toApiError(e);
    } finally {
      if (mine === seq) s.loading = false;
    }
  }
  return {
    get value() { return s.value; },
    get error() { return s.error; },
    get loading() { return s.loading; },
    reload,
  };
}
