import { beforeEach, describe, it, expect } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import PoolActivity from './PoolActivity.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { setLanguage, t } from '../lib/i18n/index.svelte';
import { connection, summary } from '../lib/stores/connection.svelte';

beforeEach(() => { connection.state = 'up'; });

const entries = [
  { at: '2026-10-10T10:00:00Z', action: 'modified', kind: 'file', path: 'notes/plan.md', device: 'LAPTOP-ID', device_name: 'laptop', origin: 'remote' },
  { at: '2026-10-10T09:00:00Z', action: 'gap', note: 'daemon was not running' },
];

describe('while paused', () => {
  it('"Waiting" is asked again when the pause begins and ends, the other parts are not', async () => {
    const base = { overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
    summary.value = base;
    const nothing = { pool: 'docs', total_items: 0, total_bytes: 0, truncated: false, files: [] };
    const fake = makeFakeIpc({ 'GET /v1/pools/p1/pending': nothing, 'GET /v1/pools/p1': { member_list: [] }, 'GET /v1/pools/p1/history': [] });
    setIpc(fake);
    connection.state = 'up';
    const asked = () => fake.calls.filter((c) => /pending|history/.test(c.path)).length;
    const r = render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    await settle();
    expect(asked()).toBe(1);
    expect(screen.getByText('Nothing is waiting, this device has everything.')).toBeInTheDocument();
    fake.fail('GET', '/v1/pools/p1/pending', { kind: 'conflict', message: 'x', code: 'paused' });
    summary.value = { ...base, overall: 'paused', paused: true };
    await settle();
    expect(screen.queryByText('Nothing is waiting, this device has everything.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Resume' })).toBeInTheDocument();
    fake.on('GET', '/v1/pools/p1/pending', nothing);
    summary.value = base;
    await settle();
    expect(screen.getByText('Nothing is waiting, this device has everything.')).toBeInTheDocument();
    await r.rerender({ id: 'p1', part: 'changes' });
    await settle();
    const before = asked();
    summary.value = { ...base, overall: 'paused', paused: true };
    await settle();
    expect(asked()).toBe(before);
    summary.value = null;
  });
});

describe('PoolActivity – changes', () => {
  it('lists changes with device name and a gap note', async () => {
    const fake = makeFakeIpc({ 'GET /v1/pools/p1/history': () => entries });
    setIpc(fake);
    render(PoolActivity, { props: { id: 'p1' } });
    expect(await screen.findByText('notes/plan.md')).toBeTruthy();
    expect(screen.getByText('laptop')).toBeTruthy();
    expect(screen.getByText('daemon was not running')).toBeTruthy();
    expect(fake.calls[0]!.path).toBe('/v1/pools/p1/history?limit=200');
  });

  it('filters by path prefix and device', async () => {
    const fake = makeFakeIpc({ 'GET /v1/pools/p1/history': () => [] });
    setIpc(fake);
    render(PoolActivity, { props: { id: 'p1' } });
    await screen.findByText(t('history.empty'));
    await fireEvent.input(screen.getByLabelText(t('history.filterPath')), { target: { value: 'notes/' } });
    await fireEvent.input(screen.getByLabelText(t('history.filterDevice')), { target: { value: 'laptop' } });
    await fireEvent.click(screen.getByRole('button', { name: t('history.apply') }));
    await waitFor(() => expect(fake.calls.at(-1)!.path).toBe('/v1/pools/p1/history?limit=200&device=laptop&path=notes%2F'));
    await settle();
    expect(fake.calls).toHaveLength(2); // initial load + one filtered request
  });

  it('shows the daemon error', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1/history': () => { throw { kind: 'not_found', message: 'no pool "p1"' }; } }));
    render(PoolActivity, { props: { id: 'p1' } });
    expect(await screen.findByText('no pool "p1"')).toBeTruthy();
  });
});

describe('PoolActivity – pending', () => {
  it('shows totals and marks a truncated list', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1/pending': () => ({ pool: 'projects', total_items: 1200, total_bytes: 5_000_000,
        files: [{ path: 'big.iso', size: 4_000_000, modified: '2026-10-10T08:00:00Z', action: 'change', group: 'in progress' }], truncated: true }),
    }));
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    expect(await screen.findByText('big.iso')).toBeTruthy();
    expect(screen.getByText(t('pending.truncated', { shown: 1, total: 1200 }))).toBeTruthy();
  });

  it('says when nothing is pending', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1/pending': () => ({ pool: 'projects', total_items: 0, total_bytes: 0, files: [], truncated: false }) }));
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    expect(await screen.findByText(t('pending.none'))).toBeTruthy();
  });
});

describe('PoolActivity – statistics and events', () => {
  it('draws one bar pair per day', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1/stats': () => ({ pool: 'projects', members: [], days: [
        { day: '2026-10-09', local: 3, remote: 1 }, { day: '2026-10-10', local: 0, remote: 5 } ] }),
    }));
    render(PoolActivity, { props: { id: 'p1', part: 'stats' } });
    expect(await screen.findAllByTestId('day')).toHaveLength(2);
  });

  // G7: assistive technology sees each day's values, translated
  it('gives every day of bars an accessible text', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1/stats': () => ({ pool: 'projects', members: [], days: [
        { day: '2026-10-09', local: 3, remote: 1 }, { day: '2026-10-10', local: 0, remote: 5 } ] }),
    }));
    render(PoolActivity, { props: { id: 'p1', part: 'stats' } });
    expect(await screen.findByRole('img', { name: '2026-10-09: 3 here, 1 from others' })).toBeTruthy();
    expect(screen.getByRole('img', { name: '2026-10-10: 0 here, 5 from others' })).toBeTruthy();
  });

  it('the accessible text of the bars follows the language', async () => {
    setLanguage('de', '');
    try {
      setIpc(makeFakeIpc({
        'GET /v1/pools/p1/stats': () => ({ pool: 'projects', members: [], days: [{ day: '2026-10-09', local: 1200, remote: 1 }] }),
      }));
      render(PoolActivity, { props: { id: 'p1', part: 'stats' } });
      expect(await screen.findByRole('img', { name: `2026-10-09: ${new Intl.NumberFormat('de').format(1200)} hier, 1 von anderen` })).toBeTruthy();
    } finally {
      setLanguage('en', '');
    }
  });

  it('marks events that did not take effect', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1/events': () => [
        { at: '2026-10-10T10:00:00Z', lamport: 7, device: 'X', device_name: 'laptop', type: 'join', text: 'laptop joined', applied: true },
        { at: '2026-10-10T10:01:00Z', lamport: 8, device: 'Y', type: 'join', text: 'node joined', applied: false, reason: 'pool closed' },
      ],
    }));
    render(PoolActivity, { props: { id: 'p1', part: 'events' } });
    expect(await screen.findByText('laptop joined')).toBeTruthy();
    expect(screen.getByText(t('events.notApplied', { reason: 'pool closed' }))).toBeTruthy();
  });
});

describe('PoolActivity – member selector and reloads', () => {
  it('asks pending for a chosen member', async () => {
    const fake = makeFakeIpc({
      'GET /v1/pools/p1': () => ({ id: 'p1', name: 'projects', member_list: [
        { device: 'SELF', name: 'me', self: true }, { device: 'LAPTOP-ID', name: 'laptop', self: false } ] }),
      'GET /v1/pools/p1/pending': () => ({ pool: 'projects', total_items: 0, total_bytes: 0, files: [], truncated: false }),
    });
    setIpc(fake);
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    const sel = await screen.findByLabelText(t('pending.device'));
    await screen.findByRole('option', { name: 'laptop' });
    await fireEvent.change(sel, { target: { value: 'LAPTOP-ID' } });
    await waitFor(() => expect(fake.calls.at(-1)!.path).toBe('/v1/pools/p1/pending?limit=200&device=LAPTOP-ID'));
  });

  it('sends one request per tab load and keeps filter text across tabs', async () => {
    const fake = makeFakeIpc({
      'GET /v1/pools/p1/history': () => [],
      'GET /v1/pools/p1/events': () => [],
    });
    setIpc(fake);
    const { rerender } = render(PoolActivity, { props: { id: 'p1' } });
    await screen.findByText(t('history.empty'));
    expect(fake.calls.filter((c) => c.path.includes('/history'))).toHaveLength(1);
    await fireEvent.input(screen.getByLabelText(t('history.filterPath')), { target: { value: 'notes/' } });
    await rerender({ part: 'events' });
    await screen.findByText(t('events.empty'));
    await rerender({ part: 'changes' });
    await waitFor(() => expect(fake.calls.filter((c) => c.path.includes('/history'))).toHaveLength(2));
    expect((screen.getByLabelText(t('history.filterPath')) as HTMLInputElement).value).toBe('notes/');
    // the reload uses the applied filter (none yet), not the unsent draft
    expect(fake.calls.at(-1)!.path).toBe('/v1/pools/p1/history?limit=200');
  });

  it('sends exactly one pending request when the member changes', async () => {
    const fake = makeFakeIpc({
      'GET /v1/pools/p1': () => ({ id: 'p1', name: 'projects', member_list: [
        { device: 'SELF', name: 'me', self: true }, { device: 'LAPTOP-ID', name: 'laptop', self: false } ] }),
      'GET /v1/pools/p1/pending': () => ({ pool: 'projects', total_items: 0, total_bytes: 0, files: [], truncated: false }),
    });
    setIpc(fake);
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    const sel = await screen.findByLabelText(t('pending.device'));
    await screen.findByRole('option', { name: 'laptop' });
    const pendingCalls = () => fake.calls.filter((c) => c.path.includes('/pending')).length;
    expect(pendingCalls()).toBe(1);
    await fireEvent.change(sel, { target: { value: 'LAPTOP-ID' } });
    await settle();
    expect(pendingCalls()).toBe(2);
  });

  it('shows no stale changes under an error after a failed reload', async () => {
    let fail = false;
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1/history': () => { if (fail) throw { kind: 'internal', message: 'daemon hiccup' }; return entries; } }));
    render(PoolActivity, { props: { id: 'p1' } });
    await screen.findByText('notes/plan.md');
    fail = true;
    await fireEvent.click(screen.getByRole('button', { name: t('history.apply') }));
    expect(await screen.findByText('daemon hiccup')).toBeTruthy();
    expect(screen.queryByText('notes/plan.md')).toBeNull();
  });

  it('shows no stale pending list under an error after a failed reload', async () => {
    let fail = false;
    const fake = makeFakeIpc({
      'GET /v1/pools/p1': () => ({ id: 'p1', name: 'projects', member_list: [{ device: 'LAPTOP-ID', name: 'laptop', self: false }] }),
      'GET /v1/pools/p1/pending': () => {
        if (fail) throw { kind: 'internal', message: 'daemon hiccup' };
        return { pool: 'projects', total_items: 1, total_bytes: 5, files: [{ path: 'big.iso', size: 5, modified: '2026-10-10T08:00:00Z', action: 'change' }], truncated: false };
      },
    });
    setIpc(fake);
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    await screen.findByText('big.iso');
    await screen.findByRole('option', { name: 'laptop' });
    fail = true;
    await fireEvent.change(screen.getByLabelText(t('pending.device')), { target: { value: 'LAPTOP-ID' } });
    expect(await screen.findByText('daemon hiccup')).toBeTruthy();
    expect(screen.queryByText('big.iso')).toBeNull();
    // the selector stays, so the user can leave the failing member
    const sel = screen.getByLabelText(t('pending.device'));
    fail = false;
    await fireEvent.change(sel, { target: { value: '' } });
    expect(await screen.findByText('big.iso')).toBeTruthy();
  });

  it('shows an unknown history action as is', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1/history': () => [{ at: '2026-10-10T10:00:00Z', action: 'renamed', path: 'a.txt' }] }));
    render(PoolActivity, { props: { id: 'p1' } });
    expect(await screen.findByText('renamed')).toBeTruthy();
  });
});

describe('PoolActivity – parts', () => {
  it('has a tab for each of its four parts and marks the open one', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/pools/M%C3%BC%20x/events': () => [] }));
    render(PoolActivity, { props: { id: 'Mü x', part: 'events' } });
    await screen.findByText(t('events.empty'));
    const tabs = screen.getAllByRole('tab');
    expect(tabs.map((x) => [x.textContent, x.getAttribute('href'), x.getAttribute('aria-selected')])).toEqual([
      ['Changes', '#/pool/M%C3%BC%20x/activity', 'false'], ['Waiting', '#/pool/M%C3%BC%20x/activity/pending', 'false'],
      ['Statistics', '#/pool/M%C3%BC%20x/activity/stats', 'false'], ['Pool events', '#/pool/M%C3%BC%20x/activity/events', 'true'],
    ]);
    expect(screen.getByRole('tabpanel', { name: 'Pool events' })).toHaveTextContent('No events.');
  });

  it('loads again by itself when the connection is back after a failure', async () => {
    connection.state = 'down';
    let up = false;
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1/history': () => { if (!up) throw { kind: 'unreachable', message: 'no socket' }; return entries; } }));
    render(PoolActivity, { props: { id: 'p1' } });
    await screen.findByText('no socket');
    up = true;
    connection.state = 'up';
    expect(await screen.findByText('notes/plan.md')).toBeTruthy();
    expect(screen.queryByText('no socket')).toBeNull();
  });
});

describe('PoolActivity – bidi', () => {
  // S3: right-to-left file or device names must not reorder the text around them.
  it('isolates paths and device names', async () => {
    const src = (await import('./PoolActivity.svelte?raw')).default as string;
    const rule = /\.path,\s*\.dev\s*\{([^}]*)\}/.exec(src);
    expect(rule?.[1]).toMatch(/unicode-bidi:\s*isolate/);
  });
});

describe('PoolActivity: without a connection, after a failure', () => {
  const nothing = { pool: 'projects', total_items: 0, total_bytes: 0, files: [], truncated: false };

  it.each([
    ['changes', 'history', [], 'No changes recorded.'],
    ['pending', 'pending', nothing, 'Nothing is waiting, this device has everything.'],
    ['events', 'events', [], 'No events.'],
  ] as const)('%s: says that there is nothing only while connected', async (part, path, answer, text) => {
    const fake = makeFakeIpc({ [`GET /v1/pools/p1/${path}`]: () => answer });
    setIpc(fake);
    render(PoolActivity, { props: { id: 'p1', part } });
    await screen.findByText(text);
    connection.state = 'down';
    await settle();
    expect(screen.queryByText(text)).toBeNull();
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Unknown');
    // what was known before may be outdated: asked for again
    const asked = () => fake.calls.filter((c) => c.path.includes(`/${path}`)).length;
    expect(asked()).toBe(1);
    connection.state = 'up';
    await settle();
    expect(asked()).toBe(2);
    expect(screen.getByText(text)).toBeInTheDocument();
  });

  it('can be asked again after a failure, with the devices to choose from', async () => {
    let fail = true;
    const answer = (v: unknown) => () => { if (fail) throw { kind: 'internal', message: 'hiccup' }; return v; };
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1': answer({ id: 'p1', name: 'projects', member_list: [{ device: 'LAPTOP-ID', name: 'laptop', self: false }] }),
      'GET /v1/pools/p1/pending': answer(nothing),
    }));
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    await screen.findByText('hiccup');
    fail = false;
    await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await settle();
    expect(screen.queryByText('hiccup')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(screen.getByText(t('pending.none'))).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'laptop' })).toBeInTheDocument();
  });

  it('names the chosen device when nothing is waiting for it', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/pools/p1': () => ({ id: 'p1', name: 'projects', member_list: [{ device: 'LAPTOP-ID', name: 'laptop', self: false }] }),
      'GET /v1/pools/p1/pending': () => nothing,
    }));
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    await screen.findByRole('option', { name: 'laptop' });
    await fireEvent.change(screen.getByLabelText('For device'), { target: { value: 'LAPTOP-ID' } });
    await settle();
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Nothing is waiting, laptop has everything.');
    expect(screen.queryByText(t('pending.none'))).toBeNull();
    expect(screen.getByText('laptop', { selector: 'bdi' })).toBeInTheDocument();
  });

  it('does not repeat an old "nothing" while it asks again after a reconnect', async () => {
    let answer: (v: unknown) => void = () => {};
    let first = true;
    setIpc(makeFakeIpc({ 'GET /v1/pools/p1/pending': () => (first ? nothing : new Promise((r) => (answer = r))) }));
    render(PoolActivity, { props: { id: 'p1', part: 'pending' } });
    await screen.findByText(t('pending.none'));
    first = false;
    connection.state = 'down';
    await settle();
    connection.state = 'up';
    await settle();
    expect(screen.queryByText(t('pending.none'))).toBeNull();
    expect(screen.getByText(t('activity.loading'))).toBeInTheDocument();
    answer(nothing);
    expect(await screen.findByText(t('pending.none'))).toBeInTheDocument();
  });
});
