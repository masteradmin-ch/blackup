import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { Explorer } from '../../../lib/explorer.svelte';
import { setLanguage } from '../../../lib/i18n/index.svelte';
import { connection } from '../../../lib/stores/connection.svelte';
import { ExplorerApi, state } from '../../../test/explorerApi';
import StateBar from './StateBar.svelte';

const local = (d: number, h: number, m: number) => state(new Date(2026, 11, d, h, m).toISOString());
const [newest, older] = [local(28, 18, 45), local(24, 17, 20)];
let api: ExplorerApi;
let ex: Explorer;
const later = (ms = 0) => vi.advanceTimersByTimeAsync(ms);

beforeEach(async () => {
  vi.useFakeTimers({ now: new Date(2026, 11, 29, 14, 10) });
  connection.state = 'up';
  api = new ExplorerApi();
  api.states = [newest, older];
});
afterEach(() => {
  ex.destroy();
  vi.useRealTimers();
});
async function show() {
  ex = new Explorer('p1');
  await later();
  render(StateBar, { props: { explorer: ex } });
}
const when = () => screen.getByTestId('explorer-state');
const step = (name: string) => screen.getByRole('button', { name });
const off = (name: string) => step(name).getAttribute('aria-disabled') === 'true';

describe('the steps', () => {
  it('lead to the next older and newer state and to now', async () => {
    await show();
    expect(when()).toHaveTextContent('State: now');
    expect([off('Older state'), off('Newer state')]).toEqual([false, true]);
    await fireEvent.click(step('Newer state'));
    expect(ex.at).toBe('');
    await fireEvent.click(step('Older state'));
    expect(when()).toHaveTextContent('State: Yesterday, 6:45 PM');
    expect(ex.at).toBe(newest.id);
    await fireEvent.click(step('Older state'));
    expect(when()).toHaveTextContent('State: Dec 24, 5:20 PM');
    expect([off('Older state'), off('Newer state')]).toEqual([true, false]);
    await fireEvent.click(step('Older state'));
    expect(ex.at).toBe(older.id);
    await fireEvent.click(step('Newer state'));
    await fireEvent.click(step('Newer state'));
    expect(ex.at).toBe('');
  });

  it('a button keeps the focus when it can go no further', async () => {
    await show();
    step('Older state').focus();
    await fireEvent.click(step('Older state'));
    await fireEvent.click(step('Older state'));
    expect(off('Older state')).toBe(true);
    expect(step('Older state')).toHaveFocus();
    expect(step('Older state')).not.toBeDisabled();
  });

  it('speaks German as the draft does', async () => {
    setLanguage('de', '');
    await show();
    expect(when()).toHaveTextContent('Stand: Jetzt');
    await fireEvent.click(step('Früherer Stand'));
    expect(when()).toHaveTextContent('Stand: Gestern, 18:45');
    expect(screen.getByPlaceholderText('Im ganzen Pool suchen')).toBeInTheDocument();
  });
});

describe('the calendar', () => {
  const calendar = () => screen.queryByRole('dialog', { name: 'Choose a state' });

  it('opens and closes with the button between them', async () => {
    await show();
    expect(when()).toHaveAttribute('aria-expanded', 'false');
    await fireEvent.click(when());
    expect(calendar()).toBeInTheDocument();
    expect(when()).toHaveAttribute('aria-expanded', 'true');
    expect(when()).toHaveAttribute('aria-controls', calendar()!.id);
    await fireEvent.click(when());
    expect(calendar()).toBeNull();
  });

  it('without a state there is none', async () => {
    api.states = [];
    await show();
    expect(when()).toHaveAttribute('aria-disabled', 'true');
    await fireEvent.click(when());
    expect(calendar()).toBeNull();
  });

  it('Escape closes it and gives the focus back', async () => {
    await show();
    await fireEvent.click(when());
    expect(document.activeElement).toBe(screen.getByTestId('calendar-day-2026-12-28'));
    await fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(calendar()).toBeNull();
    expect(when()).toHaveFocus();
  });

  it('a day shows its newest state and stays open for the times; a time closes it', async () => {
    api.states = [newest, local(24, 17, 20), local(24, 9, 30)];
    await show();
    await fireEvent.click(when());
    await fireEvent.click(screen.getByTestId('calendar-day-2026-12-24'));
    expect(ex.at).toBe(api.states[1]!.id);
    expect(calendar()).toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: '9:30 AM' }));
    expect(ex.at).toBe(api.states[2]!.id);
    expect(calendar()).toBeNull();
    expect(when()).toHaveFocus();
  });

  it('a state that goes while its time has the focus leaves it to the day, and Escape still closes', async () => {
    const both = [newest, local(24, 17, 20), local(24, 9, 30)];
    api.states = both;
    await show();
    await fireEvent.click(when());
    await fireEvent.click(screen.getByTestId('calendar-day-2026-12-24'));
    screen.getByRole('button', { name: '9:30 AM' }).focus();
    api.states = both.slice(0, 2);
    void ex.refresh();
    await later();
    expect(screen.getByTestId('calendar-day-2026-12-24')).toHaveFocus();
    await fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(calendar()).toBeNull();
    expect(when()).toHaveFocus();
  });

  it('closes when the last state goes, and stays closed', async () => {
    await show();
    await fireEvent.click(when());
    api.states = [];
    void ex.refresh();
    await later();
    expect(calendar()).toBeNull();
    expect(when()).toHaveFocus();
    api.states = [newest];
    void ex.refresh();
    await later();
    expect(calendar()).toBeNull();
  });

  it('closes when the person goes on somewhere else, without taking the focus', async () => {
    await show();
    await fireEvent.click(when());
    await fireEvent.pointerDown(document.body);
    expect(calendar()).toBeNull();
    await fireEvent.click(when());
    screen.getByRole('searchbox').focus();
    await tick();
    expect(calendar()).toBeNull();
    expect(screen.getByRole('searchbox')).toHaveFocus();
  });
});

describe('the search', () => {
  it('asks for the whole pool a moment after the last letter; Escape ends it', async () => {
    await show();
    const field = screen.getByRole('searchbox', { name: 'Search the whole pool' });
    await fireEvent.input(field, { target: { value: 'pack' } });
    await later(300);
    expect(api.browsed.at(-1)).toMatchObject({ search: 'pack', dir: '' });
    await fireEvent.keyDown(field, { key: 'Escape' });
    expect(field).toHaveValue('');
    await later(300);
    expect(api.browsed.at(-1)).toMatchObject({ search: '' });
  });

  it('is empty again once a folder is opened', async () => {
    await show();
    const field = screen.getByRole('searchbox');
    await fireEvent.input(field, { target: { value: 'pack' } });
    await later(300);
    ex.goDir('sub');
    await tick();
    expect(field).toHaveValue('');
  });
});
