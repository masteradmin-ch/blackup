<!-- One month with its days: those with a state can be chosen, below them are the times of that day. -->
<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import { clockText } from '../../../lib/explorerText';
  import type { PoolState } from '../../../lib/gen/model';
  import { currentLanguage, t } from '../../../lib/i18n/index.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';

  let { states, at, onday, onchoose }: {
    /** The newest first. */
    states: PoolState[];
    /** The ID of the state shown, '' for now. */
    at: string;
    /** A day was chosen: its newest state. The calendar stays, for the times. */
    onday: (id: string) => void;
    /** A time or "Now" ('') was chosen. */
    onchoose: (id: string) => void;
  } = $props();

  const two = (n: number) => String(n).padStart(2, '0');
  const monthKey = (d: Date) => `${d.getFullYear()}-${two(d.getMonth() + 1)}`;
  const dayKey = (d: Date) => `${monthKey(d)}-${two(d.getDate())}`;
  /** At noon, which every day has, also those on which the clock is changed. */
  const date = (y: number, m: number, d: number) => new Date(y, m, d, 12);
  const daysIn = (y: number, m: number) => date(y, m + 1, 0).getDate();
  const format = (d: Date, o: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(currentLanguage(), o).format(d);

  const byDay = $derived.by(() => {
    const days = new Map<string, PoolState[]>();
    for (const s of states) {
      const d = new Date(s.time);
      if (!(d.getUTCFullYear() > 1)) continue; // not known
      const key = dayKey(d);
      const there = days.get(key);
      if (there) there.push(s);
      else days.set(key, [s]);
    }
    return days;
  });
  const today = new Date();
  const known = $derived([...byDay.keys()].sort());
  const parse = (key: string) => {
    const [y, m, d] = key.split('-').map(Number) as [number, number, number?];
    return date(y, m - 1, d ?? 1);
  };
  const oldest = $derived(known[0] ? parse(known[0]) : today);
  const newest = $derived(known.length ? parse(known.at(-1)!) : today);
  const begin = $derived(date(oldest.getFullYear(), oldest.getMonth(), 1));
  const last = $derived(newest > today ? newest : today);
  const end = $derived(date(last.getFullYear(), last.getMonth() + 1, 0));

  const shown = untrack(() => states.find((s) => s.id === at));
  const start = untrack(() => (shown && known.includes(dayKey(new Date(shown.time))) ? parse(dayKey(new Date(shown.time))) : newest));
  /** The day that has the focus, or gets it with Tab. Its month is the one on show. */
  let cursor = $state.raw(start);
  /** The day whose times are listed. */
  let chosen = $state(untrack(() => (shown ? dayKey(start) : '')));
  /** A page with thousands of buttons would stand still. */
  const MAX_TIMES = 100;
  const all = $derived(byDay.get(chosen) ?? []);
  const times = $derived(all.filter((s, i) => i < MAX_TIMES || s.id === at));

  const weeks = $derived.by(() => {
    const [y, m] = [cursor.getFullYear(), cursor.getMonth()];
    const before = (date(y, m, 1).getDay() + 6) % 7; // from Monday
    const cells: (Date | null)[] = Array.from({ length: before }, () => null);
    for (let d = 1; d <= daysIn(y, m); d++) cells.push(date(y, m, d));
    while (cells.length % 7) cells.push(null);
    return Array.from({ length: cells.length / 7 }, (_, i) => cells.slice(i * 7, i * 7 + 7));
  });
  const weekdays = $derived(Array.from({ length: 7 }, (_, i) => date(2024, 0, 1 + i))); // a Monday
  const monthText = (d: Date) => format(d, { month: 'long', year: 'numeric' });
  const months = $derived([...new Set([...known.map((k) => k.slice(0, 7)), monthKey(cursor)])].sort().reverse());

  const clamp = (d: Date) => (d < begin ? begin : d > end ? end : d);
  /** The same day of another month, or the last one before it. */
  function inMonth(y: number, m: number): Date {
    const first = date(y, m, 1);
    return clamp(date(first.getFullYear(), first.getMonth(), Math.min(cursor.getDate(), daysIn(first.getFullYear(), first.getMonth()))));
  }
  const step = (n: number) => inMonth(cursor.getFullYear(), cursor.getMonth() + n);
  const move = (n: number) => clamp(date(cursor.getFullYear(), cursor.getMonth(), cursor.getDate() + n));
  const canPrevious = $derived(monthKey(cursor) !== monthKey(begin));
  const canNext = $derived(monthKey(cursor) !== monthKey(end));

  let grid: HTMLElement;
  const show = (el: Element) => el.scrollIntoView({ block: 'nearest' });
  const focusDay = () => grid.querySelector<HTMLElement>('button[tabindex="0"]')?.focus({ preventScroll: true });
  onMount(focusDay);

  // a new list can lack the state whose time has the focus
  let timesBox = $state<HTMLElement>();
  let had = false;
  $effect.pre(() => {
    void times;
    had = !!untrack(() => timesBox)?.contains(document.activeElement);
  });
  $effect(() => {
    void times;
    if (had && document.activeElement === document.body) focusDay();
  });

  async function key(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const weekday = (cursor.getDay() + 6) % 7;
    const months = e.shiftKey ? 12 : 1;
    const to = {
      ArrowLeft: () => move(-1), ArrowRight: () => move(1), ArrowUp: () => move(-7), ArrowDown: () => move(7),
      Home: () => move(-weekday), End: () => move(6 - weekday), PageUp: () => step(-months), PageDown: () => step(months),
    }[e.key];
    if (!to) return;
    e.preventDefault();
    cursor = to();
    await tick();
    focusDay();
  }

  function choose(d: Date) {
    const newestOfDay = byDay.get(dayKey(d))?.[0];
    cursor = d;
    if (!newestOfDay) return;
    chosen = dayKey(d);
    onday(newestOfDay.id);
  }

  function dayName(d: Date): string {
    const day = format(d, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
    const count = byDay.get(dayKey(d))?.length ?? 0;
    return count ? t('explorer.calendar.day', { day, count }) : t('explorer.calendar.dayNone', { day });
  }
</script>

<div class="month">
  <button type="button" class="btn square" aria-label={t('explorer.calendar.previous')} aria-disabled={!canPrevious} onclick={() => { if (canPrevious) cursor = step(-1); }} data-testid="calendar-previous"><Icon name="left" size={20} /></button>
  <select aria-label={t('explorer.calendar.month')} value={monthKey(cursor)} data-testid="calendar-month"
          onchange={(e) => { const d = parse(e.currentTarget.value); cursor = inMonth(d.getFullYear(), d.getMonth()); }}>
    {#each months as m (m)}<option value={m}>{monthText(parse(m))}</option>{/each}
  </select>
  <button type="button" class="btn square" aria-label={t('explorer.calendar.next')} aria-disabled={!canNext} onclick={() => { if (canNext) cursor = step(1); }} data-testid="calendar-next"><Icon name="right" size={20} /></button>
</div>
<span class="silent" aria-live="polite">{monthText(cursor)}</span>
<table bind:this={grid} role="grid" aria-label={monthText(cursor)} tabindex="-1" onkeydown={key}>
  <thead>
    <tr>{#each weekdays as d (d.getDate())}<th scope="col" abbr={format(d, { weekday: 'long' })}>{format(d, { weekday: 'short' })}</th>{/each}</tr>
  </thead>
  <tbody>
    {#each weeks as week, i (i)}
      <tr>
        {#each week as d, j (j)}
          {#if d}
            {@const id = dayKey(d)}
            <td role="gridcell" aria-selected={id === chosen}>
              <button type="button" class:on={id === chosen} class:today={id === dayKey(today)} tabindex={id === dayKey(cursor) ? 0 : -1} aria-label={dayName(d)}
                      aria-disabled={!byDay.has(id)} aria-current={id === dayKey(today) ? 'date' : undefined} onclick={() => choose(d)} data-testid="calendar-day-{id}">{d.getDate()}</button>
            </td>
          {:else}<td role="gridcell"></td>{/if}
        {/each}
      </tr>
    {/each}
  </tbody>
</table>
<div class="now">
  <p>{t('explorer.calendar.hint')}</p>
  <button type="button" class="btn" onclick={() => onchoose('')} data-testid="calendar-now">{t('explorer.now')}</button>
</div>
{#if times.length > 0}
  {@const title = t('explorer.calendar.states', { day: format(parse(chosen), { day: 'numeric', month: 'long', year: 'numeric' }) })}
  <p aria-hidden="true">{title}</p>
  <div class="times" role="group" aria-label={title} bind:this={timesBox} data-testid="calendar-times">
    {#each times as s (s.id)}
      <button type="button" class="btn" class:primary={s.id === at} aria-pressed={s.id === at} onclick={() => onchoose(s.id)} {@attach s.id === at && show} data-testid="calendar-time">{clockText(s, states)}</button>
    {/each}
  </div>
  {#if all.length > times.length}<p class="more" data-testid="calendar-more">{t('explorer.calendar.more', { count: all.length - times.length })}</p>{/if}
{/if}

<style>
  .month { display: flex; gap: 8px; margin-bottom: 8px; }
  .square { flex: none; width: 44px; padding: 0; }
  select { flex: 1; min-width: 0; min-height: 44px; padding: 0 12px; border: 1px solid var(--mut); border-radius: var(--r); background: var(--panel); color: var(--ink); font-weight: 700; }
  table { width: 100%; border-collapse: collapse; table-layout: fixed; text-align: center; }
  table:focus { outline: none; }
  th { padding: 0 0 4px; color: var(--mut); font-size: 13px; font-weight: 400; }
  td { padding: 1px; }
  td button { width: 100%; height: 44px; padding: 0; border: 0; border-radius: var(--r); background: none; color: var(--ink); font-weight: 700; cursor: pointer; }
  td button:hover { background: var(--bg); }
  td button.today { text-decoration: underline; text-underline-offset: 4px; }
  td button[aria-disabled='true'] { background: none; color: var(--mut); font-weight: 400; cursor: default; }
  td button.on { background: var(--acc); color: var(--accfg); }
  p { margin: 8px 0; color: var(--mut); font-size: 13px; }
  .now { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-top: 8px; }
  .more { margin-bottom: 0; }
  .now p { margin: 0; }
  /* A day can have many. The last row in sight is cut, so that one sees that more follow; the edge has room for the outline of the focus. */
  .times { display: flex; flex-wrap: wrap; gap: 6px; max-height: 182px; margin: -6px; padding: 6px; overflow-y: auto; }
  @media (max-height: 640px) { .times { max-height: 82px; } }
</style>
