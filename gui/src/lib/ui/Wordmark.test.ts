import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import Wordmark from './Wordmark.svelte';

/** The system's "reduce motion" setting (jsdom has no matchMedia). */
function reducedMotion(on: boolean): void {
  vi.stubGlobal('matchMedia', (query: string) => Object.assign(new EventTarget(), { matches: on && query.includes('reduced-motion') }));
}

const visibility = (value: DocumentVisibilityState) =>
  Object.defineProperty(document, 'visibilityState', { value, configurable: true });

const blinks = (container: HTMLElement) => container.querySelector('.cursor')!.classList.contains('blink');

describe('Wordmark', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    delete (document as unknown as Record<string, unknown>).visibilityState;
  });

  it('is announced as blackup, with the tagline', () => {
    render(Wordmark, { props: { blinking: false } });
    expect(screen.getByRole('img', { name: 'blackup' })).toBeInTheDocument();
    expect(screen.getByText('make it work. by masteradmin')).toBeInTheDocument();
  });

  it('blinks only while told to', async () => {
    reducedMotion(false);
    const { container, rerender } = render(Wordmark, { props: { blinking: false } });
    expect(blinks(container)).toBe(false);
    await rerender({ blinking: true });
    expect(blinks(container)).toBe(true);
  });

  it('stands still while the window is hidden', async () => {
    visibility('hidden');
    const { container } = render(Wordmark, { props: { blinking: true } });
    expect(blinks(container)).toBe(false);
    for (const [state, on] of [['visible', true], ['hidden', false]] as const) {
      visibility(state);
      await fireEvent(document, new Event('visibilitychange'));
      expect(blinks(container)).toBe(on);
    }
  });

  it('stands still with reduced motion', () => {
    reducedMotion(true);
    const { container } = render(Wordmark, { props: { blinking: true } });
    expect(blinks(container)).toBe(false);
  });
});
