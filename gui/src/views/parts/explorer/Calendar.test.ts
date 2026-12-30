import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { tick } from 'svelte';
import { setLanguage } from '../../../lib/i18n/index.svelte';
import type { PoolState } from '../../../lib/gen/model';
import Calendar from './Calendar.svelte';

const local = (y: number, m: number, d: number, h = 12, min = 0, s = 0): PoolState => {
  const time = new Date(y, m - 1, d, h, min, s).toISOString();
  return { id: `backup:${time}`, time };
};
const evening = local(2026, 12, 24, 17, 20);
const morning = local(2026, 12, 24, 9, 30);
const older = local(2026, 11, 15, 10);
const oldest = local(2024, 2, 29, 10);
const all = [evening, morning, older, oldest];

const picked = vi.fn();
const chosen = vi.fn();
const show = (at = '', states = all) => render(Calendar, { props: { states, at, onday: picked, onchoose: chosen } });
const day = (id: string) => screen.getByTestId(`calendar-day-${id}`);
const month = () => (screen.getByRole('combobox', { name: 'Month' }) as HTMLSelectElement).selectedOptions[0]!.textContent;
const focused = () => document.activeElement?.getAttribute('data-testid');
async function press(key: string, o: object = {}) {
  await fireEvent.keyDown(document.activeElement!, { key, ...o });
  await tick();
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date(2026, 11, 29, 14, 10) });
  picked.mockReset();
  chosen.mockReset();
});
afterEach(() => vi.useRealTimers());

describe('the month', () => {
  it('is that of the state shown, with the focus on its day', () => {
    show(older.id);
    expect(month()).toBe('November 2026');
    expect(focused()).toBe('calendar-day-2026-11-15');
    expect(day('2026-11-15').closest('td')).toHaveAttribute('aria-selected', 'true');
  });

  it('for now it is that of the newest state', () => {
    show('', [older, oldest]);
    expect(month()).toBe('November 2026');
    expect(focused()).toBe('calendar-day-2026-11-15');
    expect(screen.queryByRole('gridcell', { selected: true })).toBeNull();
  });

  it('begins its weeks on Monday', () => {
    show(evening.id);
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']);
    const cells = within(screen.getAllByRole('row')[1]!).getAllByRole('gridcell');
    expect(cells.map((c) => c.textContent!.trim())).toEqual(['', '1', '2', '3', '4', '5', '6']); // December 1, 2026 is a Tuesday
  });

  it('a month that begins on Monday and one that begins on Sunday', async () => {
    show('', [local(2026, 6, 3), local(2026, 2, 3)]);
    const first = () => within(screen.getAllByRole('row')[1]!).getAllByRole('gridcell').map((c) => c.textContent!.trim()).join();
    expect(first()).toBe('1,2,3,4,5,6,7'); // June
    await fireEvent.change(screen.getByRole('combobox'), { target: { value: '2026-02' } });
    expect(first()).toBe(',,,,,,1');
  });

  it('goes back and forth, not beyond the oldest state and today', async () => {
    show(older.id);
    const next = screen.getByRole('button', { name: 'Next month' });
    await fireEvent.click(next);
    expect(month()).toBe('December 2026');
    expect(next).toHaveAttribute('aria-disabled', 'true');
    await fireEvent.click(next);
    expect(month()).toBe('December 2026');
    await fireEvent.change(screen.getByRole('combobox'), { target: { value: '2024-02' } });
    expect(month()).toBe('February 2024');
    const previous = screen.getByRole('button', { name: 'Previous month' });
    expect(previous).toHaveAttribute('aria-disabled', 'true');
    await fireEvent.click(previous);
    expect(month()).toBe('February 2024');
  });

  it('one long ago is one choice away: all with a state are listed, and the one shown', async () => {
    show(older.id);
    const listed = () => within(screen.getByRole('combobox')).getAllByRole('option').map((o) => o.textContent);
    expect(listed()).toEqual(['December 2026', 'November 2026', 'February 2024']);
    await fireEvent.click(screen.getByRole('button', { name: 'Previous month' }));
    expect(listed()).toEqual(['December 2026', 'November 2026', 'October 2026', 'February 2024']);
    expect(month()).toBe('October 2026');
  });

  it('is in the language of the window', () => {
    setLanguage('de', '');
    show(evening.id);
    expect(screen.getAllByRole('columnheader')[0]).toHaveTextContent('Mo');
    expect(day('2026-12-24')).toHaveAccessibleName('Donnerstag, 24. Dezember 2026, 2 Stände');
  });
});

describe('the days', () => {
  it('only those with a state can be chosen, and all say what they are', async () => {
    show(older.id, all);
    await fireEvent.click(screen.getByRole('button', { name: 'Next month' }));
    expect(day('2026-12-24')).toHaveAccessibleName('Thursday, December 24, 2026, 2 states');
    expect(day('2026-12-24')).not.toHaveAttribute('aria-disabled', 'true');
    expect(day('2026-12-23')).toHaveAccessibleName('Wednesday, December 23, 2026, no state');
    expect(day('2026-12-23')).toHaveAttribute('aria-disabled', 'true');
    expect(day('2026-12-29')).toHaveAttribute('aria-current', 'date');
    await fireEvent.click(day('2026-12-23'));
    expect(picked).not.toHaveBeenCalled();
    await fireEvent.click(day('2026-12-24'));
    expect(picked).toHaveBeenCalledWith(evening.id); // the newest of that day
  });

  it('below them are the times of the chosen day', async () => {
    show();
    expect(screen.queryByTestId('calendar-times')).toBeNull();
    await fireEvent.click(day('2026-12-24'));
    const times = screen.getByRole('group', { name: 'States of December 24, 2026' });
    expect(within(times).getAllByRole('button').map((b) => b.textContent!.trim())).toEqual(['5:20 PM', '9:30 AM']);
    await fireEvent.click(within(times).getByRole('button', { name: '9:30 AM' }));
    expect(chosen).toHaveBeenCalledWith(morning.id);
  });

  it('the state shown is marked among the times', () => {
    show(morning.id);
    expect(screen.getByRole('button', { name: '9:30 AM' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: '5:20 PM' })).toHaveAttribute('aria-pressed', 'false');
  });

  it('of a day with very many only the newest 100 are listed, with how many more there are, and the one shown', async () => {
    const many = Array.from({ length: 250 }, (_, i) => local(2026, 12, 24, 20, 0, -i * 60));
    show(many[180]!.id, many);
    const times = () => screen.getAllByTestId('calendar-time');
    expect(times()).toHaveLength(101);
    expect(times().at(-1)).toHaveAttribute('aria-pressed', 'true');
    expect(times().at(-1)).toHaveTextContent('5:00 PM');
    expect(screen.getByTestId('calendar-more')).toHaveTextContent(/^149 more states of this day are not listed\. The arrows go there one by one\.$/);
  });

  it.each([
    ['en', 101, '1 more state of this day is not listed. The arrows go there.'], ['en', 102, '2 more states of this day are not listed. The arrows go there one by one.'],
    ['de', 101, '1 weiterer Stand dieses Tages steht hier nicht. Die Pfeile führen dorthin.'], ['de', 102, '2 weitere Stände dieses Tages stehen hier nicht. Die Pfeile führen einzeln dorthin.'],
  ])('says in %s that of %i not all are listed', (language, n, words) => {
    setLanguage(language, '');
    const many = Array.from({ length: n }, (_, i) => local(2026, 12, 24, 20, 0, -i * 60));
    show(many[0]!.id, many);
    expect(screen.getByTestId('calendar-more').textContent).toBe(words);
  });

  it('of a day with 100 all are listed', () => {
    const many = Array.from({ length: 100 }, (_, i) => local(2026, 12, 24, 20, 0, -i * 60));
    show(many[99]!.id, many);
    expect(screen.getAllByTestId('calendar-time')).toHaveLength(100);
    expect(screen.queryByTestId('calendar-more')).toBeNull();
  });

  it('two in one minute show their seconds', () => {
    const [b, a] = [local(2026, 12, 24, 17, 20, 40), local(2026, 12, 24, 17, 20, 5)];
    show(b.id, [b, a]);
    expect(screen.getAllByTestId('calendar-time').map((x) => x.textContent!.trim())).toEqual(['5:20:40 PM', '5:20:05 PM']);
  });

  it('"Now" leads back', async () => {
    show(evening.id);
    await fireEvent.click(screen.getByRole('button', { name: 'Now' }));
    expect(chosen).toHaveBeenCalledWith('');
  });

  it('a state with an unknown time does not make centuries of months', () => {
    show('', [evening, { id: 'backup:x', time: '0001-01-01T00:00:00Z' }]);
    expect(within(screen.getByRole('combobox')).getAllByRole('option')).toHaveLength(1);
  });
});

describe('the doubled hour', () => {
  const zone = process.env.TZ;
  beforeEach(() => { process.env.TZ = 'Europe/Zurich'; });
  afterEach(() => { if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone; });

  it('shows both with their offset, on the same day', () => {
    const [b, a] = ['2026-10-25T01:30:00Z', '2026-10-25T00:30:00Z'].map((time) => ({ id: time, time }));
    show(b!.id, [b!, a!]);
    expect(day('2026-10-25')).toHaveAccessibleName('Sunday, October 25, 2026, 2 states');
    expect(screen.getAllByTestId('calendar-time').map((x) => x.textContent!.replaceAll(' ', ' ').trim())).toEqual(['2:30 AM GMT+1', '2:30 AM GMT+2']);
  });

  it('the arrow keys pass the days with 25 and 23 hours one by one', async () => {
    show('', [{ id: 'n', time: '2026-10-26T10:00:00Z' }, { id: 'o', time: '2026-03-01T10:00:00Z' }]);
    await press('ArrowLeft');
    expect(focused()).toBe('calendar-day-2026-10-25');
    await press('ArrowLeft');
    expect(focused()).toBe('calendar-day-2026-10-24');
    await press('ArrowRight');
    await press('ArrowRight');
    expect(focused()).toBe('calendar-day-2026-10-26');
  });
});

describe('the keyboard', () => {
  it('one day is in the tab order', () => {
    show(evening.id);
    expect(screen.getAllByTestId(/^calendar-day-/).filter((b) => b.tabIndex === 0)).toEqual([day('2026-12-24')]);
  });

  it.each([
    ['ArrowLeft', {}, '2026-12-23'], ['ArrowRight', {}, '2026-12-25'], ['ArrowUp', {}, '2026-12-17'], ['ArrowDown', {}, '2026-12-31'],
    ['Home', {}, '2026-12-21'], ['End', {}, '2026-12-27'], ['PageUp', {}, '2026-11-24'], ['PageUp', { shiftKey: true }, '2025-12-24'],
  ])('%s %j leads to %s', async (key, o, to) => {
    show(evening.id);
    await press(key, o);
    expect(focused()).toBe(`calendar-day-${to}`);
    expect(document.activeElement).toHaveAttribute('tabindex', '0');
  });

  it('goes over the end of a month, and stops at the ends of the calendar', async () => {
    show(older.id);
    await press('PageDown');
    expect(focused()).toBe('calendar-day-2026-12-15');
    await press('PageDown');
    expect(focused()).toBe('calendar-day-2026-12-31');
    await press('ArrowRight');
    expect(focused()).toBe('calendar-day-2026-12-31');
    await press('PageUp');
    expect(focused()).toBe('calendar-day-2026-11-30'); // November has no 31st
    await press('ArrowRight');
    expect(focused()).toBe('calendar-day-2026-12-01');
    for (let i = 0; i < 4; i++) await press('PageUp', { shiftKey: true });
    expect(focused()).toBe('calendar-day-2024-02-01');
  });
});
