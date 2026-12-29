import { vi } from 'vitest';

/** Replaces matchMedia (jsdom has none) by a system preference the test can change. */
export function fakeColorScheme(dark = false) {
  const cbs = new Set<() => void>();
  const query = {
    get matches() { return dark; },
    addEventListener: (_: string, cb: () => void) => { cbs.add(cb); },
    removeEventListener: (_: string, cb: () => void) => { cbs.delete(cb); },
  };
  vi.stubGlobal('matchMedia', () => query);
  return {
    setDark(v: boolean) { dark = v; cbs.forEach((cb) => cb()); },
    listeners: () => cbs.size,
  };
}
