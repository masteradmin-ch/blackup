import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/svelte';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { setIpc } from '../../lib/ipc';
import { setLanguage } from '../../lib/i18n/index.svelte';
import { parse, route } from '../../lib/router.svelte';
import { connection, summary } from '../../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../../lib/stores/topics.svelte';
import { _resetNeedsForTests, knowAlarms } from '../../lib/needs.svelte';
import type { PoolSummary, WatchSummary } from '../../lib/gen/model';
import Sidebar from './Sidebar.svelte';

const pool = (id: string, name: string, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name, path: `/data/${id}`, status: 'member', open: true, members: 3, online: 2, state: 'idle',
  completion: 100, members_synced: 2, other_members: 2, member_list: [], keep_versions_s: 604800, ...over,
});
const sum = (over: Partial<WatchSummary> = {}): WatchSummary => ({
  overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [], ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  _resetTopicsForTests();
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  summary.value = sum();
  _resetNeedsForTests();
  route.current = parse('#/');
});

async function show(pools: PoolSummary[] = []) {
  fake.on('GET', '/v1/pools', pools);
  const r = render(Sidebar);
  await settle();
  return r;
}
const poolLinks = () => within(screen.getByRole('list', { name: 'Pools' })).getAllByRole('link');
const current = () => screen.getAllByRole('link').filter((a) => a.hasAttribute('aria-current'));

describe('Sidebar', () => {
  it('leads to the four pages and to "Add pool"', async () => {
    await show();
    const links = ['nav-overview', 'nav-backup', 'nav-notifications', 'nav-settings', 'nav-add'].map((id) => {
      const a = screen.getByTestId(id);
      return [a.textContent?.trim(), a.getAttribute('href')];
    });
    expect(links).toEqual([
      ['Overview', '#/'], ['Hub & backup', '#/backup'], ['Messages', '#/notifications'], ['Settings', '#/settings'], ['Add pool', '#/add'],
    ]);
    expect(screen.getByRole('navigation', { name: 'Main navigation' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'blackup' })).toBeInTheDocument();
  });

  it('speaks German', async () => {
    setLanguage('de', '');
    await show();
    expect(['nav-overview', 'nav-backup', 'nav-notifications', 'nav-settings', 'nav-add'].map((id) => screen.getByTestId(id).textContent?.trim()))
      .toEqual(['Übersicht', 'Hub und Backup', 'Meldungen', 'Einstellungen', 'Pool hinzufügen']);
  });

  it('counts the open messages', async () => {
    await show();
    expect(screen.queryByTestId('nav-notifications-badge')).toBeNull();
    summary.value = sum({ alarms_unacked: 2 });
    await settle();
    expect(screen.getByTestId('nav-notifications-badge')).toHaveTextContent('2');
    expect(screen.getByRole('link', { name: 'Messages 2' })).toBeInTheDocument();
    knowAlarms({ alarms: [{ id: 'h1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z', on_hub: true }] } as never);
    await settle();
    expect(screen.getByRole('link', { name: 'Messages 3' })).toBeInTheDocument();
    connection.state = 'down'; // the last count is not current
    await settle();
    expect(screen.queryByTestId('nav-notifications-badge')).toBeNull();
  });

  it('says the state of each pool in words', async () => {
    summary.value = sum({ problems: [{ kind: 'conflict', pool_id: 'p3', pool: 'offers', count: 1 }] });
    await show([
      pool('p1', 'docs'), pool('p2', 'photos', { completion: 64 }), pool('p3', 'offers'), pool('p4', 'music', { error: 'gone' }),
      pool('p5', 'old', { status: 'rejected' }),
    ]);
    expect(poolLinks().map((a) => [a.getAttribute('href'), a.querySelector('.dot')!.classList[1]])).toEqual([
      ['#/pool/p1', 'ok'], ['#/pool/p2', 'syncing'], ['#/pool/p3', 'problem'], ['#/pool/p4', 'problem'], ['#/pool/p5', 'problem'],
    ]);
    for (const name of ['Up to date docs', 'Transferring (64%) photos', 'Needs you offers', 'Folder error music', 'Not admitted old']) {
      expect(screen.getByRole('link', { name })).toBeInTheDocument();
    }
  });

  it('shows it as a sign too, also next to a long name', async () => {
    summary.value = sum({ problems: [{ kind: 'conflict', pool_id: 'p3', pool: 'offers', count: 1 }] });
    await show([
      pool('p1', 'docs'), pool('p2', 'photos '.repeat(30), { completion: 64.9 }), pool('p3', 'offers'), pool('p4', 'music', { state: 'unknown' }),
    ]);
    const signs = poolLinks().map((a) => a.querySelector('.sign'));
    expect(signs.map((s) => s?.textContent)).toEqual([undefined, '64%', '!', '?']);
    for (const s of signs.slice(1)) {
      expect(s).toHaveAttribute('aria-hidden', 'true');
      expect(getComputedStyle(s!).flexShrink).toBe('0');
    }
    expect(screen.getByRole('link', { name: 'Unknown music' })).toBeInTheDocument();
  });

  it('says when the list could not be loaded, and when it is there again', async () => {
    await show([pool('p1', 'docs')]);
    fake.fail('GET', '/v1/pools', { kind: 'internal', message: 'busy', code: null });
    await reloadTopics('all');
    await settle();
    expect(screen.getByRole('status')).toHaveTextContent('The pools could not be loaded.');
    expect(screen.getByRole('link', { name: 'Unknown docs' })).toBeInTheDocument();
    connection.state = 'down'; // then the banner says why
    await settle();
    expect(screen.queryByRole('status')).toBeNull();
    connection.state = 'up';
    fake.on('GET', '/v1/pools', [pool('p1', 'docs')]);
    await reloadTopics('all');
    await settle();
    expect(screen.queryByRole('status')).toBeNull();
    expect(screen.getByRole('link', { name: 'Up to date docs' })).toBeInTheDocument();
  });

  it('scrolls to the pool that is shown, only when the page changes', async () => {
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(() => {});
    await show(Array.from({ length: 30 }, (_, i) => pool(`p${i}`, `pool ${i}`)));
    scroll.mockClear();
    route.current = parse('#/pool/p29');
    await settle();
    expect(scroll.mock.contexts).toEqual([poolLinks()[29]]);
    expect(scroll).toHaveBeenCalledWith({ block: 'nearest' });
    await reloadTopics('all');
    summary.value = sum({ overall: 'syncing' });
    await settle();
    expect(scroll).toHaveBeenCalledTimes(1);
  });

  it.each(['down', 'connecting'] as const)('knows no state while the connection is %s', async (state) => {
    summary.value = sum({ problems: [{ kind: 'conflict', pool_id: 'p1', pool: 'docs', count: 1 }] });
    await show([pool('p1', 'docs'), pool('p2', 'photos', { completion: 64 })]);
    connection.state = state;
    await settle();
    expect(screen.getByRole('link', { name: 'Unknown docs' }).querySelector('.dot')).toHaveClass('down');
    expect(screen.getByRole('link', { name: 'Unknown photos' })).toBeInTheDocument();
  });

  it.each([
    ['#/', 'nav-overview'], ['#/backup', 'nav-backup'], ['#/notifications', 'nav-notifications'], ['#/settings', 'nav-settings'],
    ['#/device', 'nav-settings'], ['#/traffic', 'nav-settings'], ['#/add', 'nav-add'], ['#/create', 'nav-add'], ['#/join', 'nav-add'],
  ])('%s is marked at %s', async (hash, testid) => {
    route.current = parse(hash);
    await show([pool('p1', 'docs')]);
    expect(current()).toEqual([screen.getByTestId(testid)]);
    expect(current()[0]).toHaveAttribute('aria-current', 'page');
  });

  it('marks the pool that is shown, by ID or name', async () => {
    // p1 is also the name of the second one: the ID counts first
    await show([pool('p1', 'docs'), pool('p2', 'p1')]);
    const [docs, second] = poolLinks();
    for (const hash of ['#/pool/p1', '#/pool/docs/versions', '#/pool/p1/invite']) {
      route.current = parse(hash);
      await settle();
      expect(current(), hash).toEqual([docs]);
    }
    route.current = parse('#/pool/p2');
    await settle();
    expect(current()).toEqual([second]);
    route.current = parse('#/pool/gone');
    await settle();
    expect(current()).toEqual([]);
  });

  it('keeps untrusted names whole, as text and apart from their surroundings', async () => {
    const names = ['é'.repeat(127) + 'a', '\u202Egnp.exe', '<b>x</b>'];
    await show(names.map((n, i) => pool(`p${i}`, n)));
    names.forEach((n, i) => {
      const el = poolLinks()[i]!.querySelector('bdi')!;
      expect(el.textContent).toBe(n);
      expect(el).toHaveAttribute('title', n);
      expect(el).toHaveClass('ellipsis');
    });
  });

  it('30 pools share one scrolling list, "Add pool" stays outside of it', async () => {
    await show(Array.from({ length: 30 }, (_, i) => pool(`p${i}`, `pool ${i}`)));
    const list = screen.getByRole('list', { name: 'Pools' });
    expect(poolLinks()).toHaveLength(30);
    expect(getComputedStyle(list).overflowY).toBe('auto');
    expect(list).not.toContainElement(screen.getByTestId('nav-add'));
  });

  it('without pools there is no empty list', async () => {
    await show();
    expect(screen.queryByRole('list', { name: 'Pools' })).toBeNull();
  });

  it('paused: the pools say so with a sign, and below them is the button', async () => {
    connection.apiLevel = 5;
    summary.value = sum({ overall: 'paused', paused: true, problems: [{ kind: 'conflict', pool_id: 'p2', pool: 'offers', count: 1 }] });
    await show([pool('p1', 'docs', { state: 'paused', completion: 0 }), pool('p2', 'offers', { state: 'paused', completion: 0 })]);
    expect(poolLinks().map((a) => [a.querySelector('.dot')!.classList[1], a.querySelector('.sign')!.textContent])).toEqual([['paused', '‖'], ['problem', '!']]);
    expect(screen.getByRole('link', { name: 'Paused docs' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Paused, needs you offers' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Resume' })).toBeInTheDocument();
    connection.apiLevel = 4;
    await settle();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('follows the watch stream', async () => {
    await show([pool('p1', 'docs')]);
    fake.on('GET', '/v1/pools', [pool('p1', 'docs'), pool('p2', 'photos')]);
    await reloadTopics(['pools']);
    await settle();
    expect(poolLinks()).toHaveLength(2);
  });

  it('the cursor blinks only while this device transfers', async () => {
    const { container } = await show();
    expect(container.querySelector('.cursor')).not.toHaveClass('blink');
    summary.value = sum({ overall: 'syncing' });
    await settle();
    expect(container.querySelector('.cursor')).toHaveClass('blink');
    summary.value = sum({ overall: 'syncing', pause_change: 'starting' }); // nothing moves yet
    await settle();
    expect(container.querySelector('.cursor')).not.toHaveClass('blink');
    summary.value = sum({ overall: 'paused', paused: true });
    await settle();
    expect(container.querySelector('.cursor')).not.toHaveClass('blink');
    summary.value = sum({ overall: 'syncing' });
    connection.state = 'down';
    await settle();
    expect(container.querySelector('.cursor')).not.toHaveClass('blink');
  });
});
