import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { FakeIpc, settle } from './test/fakeIpc';
import { setIpc } from './lib/ipc';
import { navigate, parse, route, versionsPath } from './lib/router.svelte';
import { connection, summary } from './lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from './lib/stores/topics.svelte';
import type { PoolDetail } from './lib/gen/model';
import App from './App.svelte';

const pool: PoolDetail = {
  id: 'p1', name: 'docs', path: '/data/docs', status: 'member', open: true, members: 1, online: 0, state: 'idle',
  completion: 100, members_synced: 0, other_members: 0, member_list: [], conflicts: 0, keep_versions_s: 604800,
} as unknown as PoolDetail;

let fake: FakeIpc;
beforeEach(async () => {
  _resetTopicsForTests();
  fake = new FakeIpc();
  fake.on('GET', '/v1/pools', [pool]);
  fake.on('GET', '/v1/pools/p1', pool);
  fake.on('GET', '/v1/pools/docs', pool);
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  summary.value = { overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [] };
  location.hash = '#/';
  await settle();
  route.current = parse('#/');
});

async function go(path: string) {
  navigate(path);
  await settle();
}
const main = () => screen.getByRole('main');

describe('App', () => {
  it('every page of v0.6.0 is shown below the new shell', async () => {
    render(App);
    await settle();
    const pages: [string, () => HTMLElement][] = [
      ['/', () => screen.getByTestId('overview')],
      ['/create', () => screen.getByTestId('create-name')],
      ['/join', () => screen.getByTestId('join-code')],
      ['/pool/p1', () => screen.getByTestId('pool-detail')],
      ['/pool/p1/conflicts', () => screen.getByRole('tab', { name: 'Conflicts', selected: true })],
      ['/pool/p1/activity', () => screen.getByRole('tab', { name: 'Pool events' })],
      ['/pool/p1/versions', () => screen.getByTestId('explorer-old-daemon')],
      ['/pool/p1/settings', () => screen.getByRole('button', { name: 'Leave pool' })],
      ['/pool/p1/invite', () => screen.getByRole('heading', { level: 1, name: /Invite/ })],
      ['/backup', () => screen.getByRole('heading', { level: 1, name: 'Hub & backup' })],
      ['/notifications', () => screen.getByRole('heading', { level: 1, name: 'Messages' })],
      ['/device', () => screen.getByRole('heading', { level: 2, name: 'This device' })],
      ['/traffic', () => screen.getByRole('heading', { level: 2, name: 'Traffic' })],
      ['/updates', () => screen.getByRole('heading', { level: 2, name: 'Updates' })],
      ['/settings', () => screen.getByRole('heading', { level: 1, name: 'Settings' })],
      ['/nope', () => screen.getByText(/Not found/)],
    ];
    for (const [path, find] of pages) {
      await go(path);
      expect(main(), path).toContainElement(find());
    }
  });

  it('a link to a file opens its folder with its history, every time, also after going elsewhere in the tab', async () => {
    connection.apiLevel = 6;
    const [file, other] = ['Bills #1/100% für?.txt', 'Bills #1/b.txt'];
    fake.on('POST', '/v1/explorer/states', { pool: 'docs', pool_id: 'p1', states: [], list: { origin: 'none', reachable: true, incomplete: false } });
    const rows = [file, other].map((p) => ({ name: p.split('/')[1], path: p, kind: 'file', size: 1, files: 0, status: 'here' }));
    fake.on('POST', '/v1/explorer/browse', (b: { dir: string }) => ({ dir: b.dir, at: '', entries: b.dir === 'Bills #1' ? rows : [], total: 2, more: false, bytes: 0, files: 2 }));
    fake.on('POST', '/v1/explorer/history', (b: { path: string }) => ({ path: b.path, kind: 'file', entries: [], more: false }));
    render(App);
    await go(versionsPath('p1', file));
    const opened = () => screen.getAllByTestId('file-history').map((b) => b.getAttribute('aria-expanded'));
    await vi.waitFor(() => expect(opened()).toEqual(['true', 'false']));
    await fireEvent.click(within(screen.getByTestId('explorer-crumbs')).getByRole('button', { name: 'docs' }));
    await settle();
    expect(screen.queryAllByTestId('file-row')).toHaveLength(0);
    await go(versionsPath('p1', file));
    await vi.waitFor(() => expect(opened()).toEqual(['true', 'false']));
    // the tab itself, clicked while it is open, changes nothing
    await fireEvent.click(screen.getByTestId('pool-versions'));
    await settle();
    expect(opened()).toEqual(['true', 'false']);
  });

  it('says that blackup is not running once: in the overview\'s box, elsewhere in the banner', async () => {
    render(App);
    connection.state = 'down';
    for (const path of ['/', '/backup']) {
      await go(path);
      expect(screen.getAllByTestId('daemon-down'), path).toHaveLength(1);
      expect(main().contains(screen.getByTestId('daemon-down')), path).toBe(path === '/');
    }
  });

  it('"Add pool" offers both ways', async () => {
    render(App);
    await go('/add');
    expect(screen.getByRole('heading', { level: 1, name: 'Add pool' })).toBeInTheDocument();
    expect(screen.getByTestId('nav-create')).toHaveAttribute('href', '#/create');
    expect(screen.getByTestId('nav-join')).toHaveAttribute('href', '#/join');
  });

  it('a switch of the way keeps what was typed, leaving "Add pool" forgets it', async () => {
    render(App);
    await go('/join');
    await fireEvent.input(screen.getByTestId('join-code'), { target: { value: 'BLK1-SECRET' } });
    for (const path of ['/create', '/add', '/join']) await go(path);
    expect(screen.getByTestId('join-code')).toHaveValue('BLK1-SECRET');
    await go('/');
    await go('/join');
    expect(screen.getByTestId('join-code')).toHaveValue('');
  });

  it.each([['/device', 'This device'], ['/updates', 'Updates'], ['/traffic', 'Traffic']])('%s leads to its section of the settings, from elsewhere and from the page itself', async (path, name) => {
    render(App);
    for (const from of ['/pool/p1', '/settings']) {
      await go(from);
      await go(path);
      expect(screen.getByRole('heading', { level: 2, name })).toHaveFocus();
    }
  });

  it('"Go to Updates" of the banner works again while its section is open, and "back" leads to where it was clicked', async () => {
    connection.apiLevel = 1;
    render(App);
    await go('/backup');
    const link = () => within(screen.getByTestId('daemon-too-old')).getByRole('link', { name: 'Go to Updates' });
    const updates = () => screen.getByRole('heading', { level: 2, name: 'Updates' });
    link().click();
    await settle();
    expect(updates()).toHaveFocus();
    link().focus();
    link().click(); // the address stays the same
    await settle();
    expect(updates()).toHaveFocus();
    history.back();
    await vi.waitFor(() => expect(location.hash).toBe('#/backup'));
    await settle();
    expect(screen.getByRole('heading', { level: 1, name: 'Hub & backup' })).toBeInTheDocument();
  });

  it('a new page gets the focus and starts at the top, the first one does not take it', async () => {
    render(App);
    await settle();
    expect(document.body).toHaveFocus();
    screen.getByTestId('nav-backup').focus();
    document.documentElement.scrollTop = 300;
    await go('/backup');
    expect(main()).toHaveFocus();
    expect(document.documentElement.scrollTop).toBe(0);
    // also from the tray, with the focus still where the last change put it
    document.documentElement.scrollTop = 300;
    await go('/pool/p1');
    expect(main()).toHaveFocus();
    expect(document.documentElement.scrollTop).toBe(0);
  });

  it('the focus stays on the tabs of a pool, also when it is opened by its name', async () => {
    render(App);
    await go('/pool/docs');
    screen.getByRole('tab', { name: 'Devices' }).focus();
    for (const [key, name] of [['ArrowRight', 'Conflicts'], ['ArrowRight', 'Activity']] as const) {
      await fireEvent.keyDown(document.activeElement!, { key });
      const tab = screen.getByRole('tab', { name });
      expect(tab).toHaveFocus();
      await go(tab.getAttribute('href')!.slice(1));
      expect(screen.getByRole('tab', { name, selected: true })).toBe(tab);
      expect(tab).toHaveFocus();
    }
    const part = screen.getByRole('tab', { name: 'Statistics' });
    part.focus();
    await go(part.getAttribute('href')!.slice(1));
    expect(part).toHaveFocus();
    expect(screen.getByRole('tab', { name: 'Activity' })).toHaveAttribute('aria-selected', 'true');
  });

  it('the tabs of "Messages" keep the focus and what is typed', async () => {
    fake.on('GET', '/v1/remote', { target: '' });
    fake.on('GET', '/v1/notify/status', { channels: [{ name: 'mail', enabled: false, events: [], target: 'not set up', pending: 0, dropped: 0 }],
      alarms: [], alarm_after_s: 21600, disk_min_free_pct: 10, remind_s: 0, stale: [] });
    fake.on('GET', '/v1/notify/history', []);
    render(App);
    await go('/notifications/channels');
    await fireEvent.click(screen.getByRole('button', { name: 'Change: Email' }));
    await fireEvent.input(screen.getByLabelText('SMTP host'), { target: { value: 'smtp.example.org' } });
    const earlier = screen.getByRole('tab', { name: 'Earlier' });
    earlier.focus();
    await go(earlier.getAttribute('href')!.slice(1));
    expect(earlier).toHaveFocus();
    expect(main()).toHaveTextContent('No earlier messages.');
    await go('/notifications/channels');
    expect(screen.getByRole('textbox', { name: 'SMTP host' })).toHaveValue('smtp.example.org');
  });

  it('news from the watch stream move neither focus nor page', async () => {
    render(App);
    await go('/create');
    const field = screen.getByTestId('create-name');
    field.focus();
    await fireEvent.input(field, { target: { value: 'photos' } });
    document.documentElement.scrollTop = 40;
    summary.value = { ...summary.value!, overall: 'syncing', alarms_unacked: 1 };
    await reloadTopics('all');
    await settle();
    expect(screen.getByTestId('create-name')).toHaveFocus();
    expect(screen.getByTestId('create-name')).toHaveValue('photos');
    expect(document.documentElement.scrollTop).toBe(40);
  });
});
