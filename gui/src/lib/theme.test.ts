import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeColorScheme } from '../test/colorScheme';
import { applyTheme } from './theme.svelte';

let system: ReturnType<typeof fakeColorScheme>;
const shown = () => document.documentElement.dataset.theme;

beforeEach(() => { system = fakeColorScheme(); });
afterEach(() => vi.unstubAllGlobals());

describe('applyTheme', () => {
  it('shows a fixed theme whatever the system prefers', () => {
    applyTheme('dark');
    expect(shown()).toBe('dark');
    system.setDark(true);
    applyTheme('light');
    expect(shown()).toBe('light');
    system.setDark(false);
    system.setDark(true);
    expect(shown()).toBe('light');
  });

  it('system: resolves the preference and follows its changes', () => {
    system.setDark(true);
    applyTheme('system');
    expect(shown()).toBe('dark');
    system.setDark(false);
    expect(shown()).toBe('light');
    system.setDark(true);
    expect(shown()).toBe('dark');
  });

  it('listens once, and not at all with a fixed theme', () => {
    applyTheme('system');
    applyTheme('system');
    expect(system.listeners()).toBe(1);
    applyTheme('dark');
    expect(system.listeners()).toBe(0);
  });
});
