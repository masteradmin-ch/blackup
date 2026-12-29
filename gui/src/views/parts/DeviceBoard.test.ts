import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, within } from '@testing-library/svelte';
import type { MemberView, PoolSummary } from '../../lib/gen/model';
import { setIpc } from '../../lib/ipc';
import { setLanguage } from '../../lib/i18n/index.svelte';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { _resetNeedsForTests, knowAlarms } from '../../lib/needs.svelte';
import DeviceBoard from './DeviceBoard.svelte';

const member = (device: string, name: string, over: Partial<MemberView> = {}): MemberView => ({
  device, name, self: false, online: true, completion: 100, need_files: 0, need_bytes: 0, addresses: [], ...over,
});
const me = member('SELF', 'laptop', { self: true, completion: undefined });
const pool = (id: string, name: string, over: Partial<PoolSummary> = {}): PoolSummary => ({
  id, name, path: `/data/${name}`, status: 'member', open: true, members: 2, online: 1, state: 'idle',
  completion: 100, members_synced: 1, other_members: 1, member_list: [me], keep_versions_s: 604800, ...over,
});

let fake: FakeIpc;
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-28T10:00:00') });
  setLanguage('en', '');
  _resetNeedsForTests();
  fake = new FakeIpc();
  fake.battery = true;
  setIpc(fake);
});
afterEach(() => { vi.useRealTimers(); });
async function show(pools: PoolSummary[], opts: { stale?: boolean; paused?: boolean } = {}) {
  render(DeviceBoard, { pools, stale: false, paused: false, ...opts });
  await settle();
}
const heads = () => screen.getAllByRole('columnheader').map((h) => h.textContent!.trim());
const row = (name: string) => screen.getByTestId(`pool-row-${name}`);
const cells = (name: string) => within(row(name)).getAllByRole('cell').map((c) => c.textContent!.replace(/\s+/g, ' ').trim());
/** The icon's path, which is all that tells them apart. */
const icon = (device: string) => screen.getByTestId(`device-icon-${device}`).querySelector('path')!.getAttribute('d');
const LAPTOP = 'M5 5h14v10H5zM2 19h20';
const DESKTOP = 'M3 4h18v12H3zM12 16v4M8 20h8';
const SERVER = 'M4 4h16v7H4zM4 13h16v7H4zM8 7.5h.01M8 16.5h.01';

describe('table', () => {
  it('has a row per pool and a column per device', async () => {
    await show([
      pool('p1', 'docs', { member_list: [member('D', 'desktop', { online: false, completion: 80, need_files: 12, last_seen: '2026-12-20T14:32:00' }), me] }),
      pool('p2', 'music', { completion: 64.9 }),
    ]);
    expect(within(screen.getByRole('table', { name: 'Pools and devices' })).getAllByRole('row')).toHaveLength(3);
    expect(heads()).toEqual(['Pools', 'laptop', 'desktop']);
    expect(within(row('docs')).getByRole('rowheader')).toHaveTextContent('docs /data/docs');
    expect(cells('docs')).toEqual(['Up to date', expect.stringMatching(/^Offline, 12 files missing Last seen Dec 20, 2:32\sPM$/)]);
    expect(cells('music')).toEqual(['64%', '–']);
    expect(within(row('music')).getByRole('cell', { name: 'Not in this pool' })).toBeInTheDocument();
    expect(within(row('docs')).getByRole('link', { name: 'docs' })).toHaveAttribute('href', '#/pool/p1');
  });

  it('in German', async () => {
    setLanguage('de', '');
    await show([pool('p1', 'docs', { completion: 64, member_list: [me, member('D', 'desktop', { online: false, need_files: 1, last_seen: '2026-12-20T14:32:00' })] })]);
    expect(cells('docs')).toEqual([expect.stringMatching(/^64\s%$/), 'Offline, 1 Datei fehlt Zuletzt gesehen 20. Dez., 14:32']);
  });

  it('paused and stale', async () => {
    const list = [me, member('D', 'desktop', { online: false, last_seen: '2026-12-20T14:32:00' })];
    await show([pool('p1', 'docs', { member_list: list })], { paused: true });
    expect(cells('docs')).toEqual(['Paused', 'Unknown']);
    document.body.replaceChildren();
    await show([pool('p1', 'docs', { member_list: list, error: 'x' })], { paused: true, stale: true });
    expect(cells('docs')).toEqual(['Unknown', 'Unknown']);
    expect(row('docs')).not.toHaveTextContent('Folder error'); // only the last known state
  });

  it.each([
    ['Joining', { status: 'joining' }], ['Leaving', { status: 'leaving' }], ['Removed', { status: 'removed' }],
    ['Not admitted', { status: 'rejected', error: 'join not accepted yet' }], ['Folder error', { error: 'marker missing' }],
  ])('says "%s" below the name', async (text, over) => {
    await show([pool('p1', 'docs', over), pool('p2', 'music')]);
    expect(within(row('docs')).getByRole('rowheader')).toHaveTextContent(`docs ${text} /data/docs`);
    expect(cells('docs')[0]).not.toBe('Up to date');
    expect(within(row('music')).getByRole('rowheader')).toHaveTextContent('music /data/music');
  });

  it('says why in the tooltip, in the words of the pool\'s page', async () => {
    await show([pool('p1', 'docs', { status: 'rejected', error: 'join not accepted yet' }), pool('p2', 'music', { error: 'marker missing' })]);
    expect(within(row('docs')).getByText('Not admitted').title).toMatch(/^The invite code may be old/);
    expect(within(row('music')).getByText('Folder error').title).toBe('Folder error: marker missing');
  });

  it.each([['Joining', 'joining'], ['Removed', 'removed'], ['Leaving', 'leaving']])('"%s" also with an open alarm of the hub', async (text, status) => {
    knowAlarms({ alarms: [{ id: 'h1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-12-28T08:00:00Z', on_hub: true, pool_id: 'p1' }] } as never);
    await show([pool('p1', 'docs', { status, member_list: [] }), pool('p2', 'music', { member_list: [me, member('D', 'desktop')] })]);
    expect(within(row('docs')).getByRole('rowheader')).toHaveTextContent(`docs ${text} /data/docs`);
    expect(within(row('docs')).getByText(text)).toHaveClass('problem'); // the colour as in the sidebar
    expect(cells('docs')).toEqual(['–', 'Unknown']);
    expect(within(row('docs')).getByRole('cell', { name: text })).toHaveTextContent('–');
    expect(screen.queryByRole('cell', { name: 'Not in this pool' })).toBeNull();
  });

  it('two devices of one name are told apart, long and right-to-left names are kept whole', async () => {
    const rtl = 'מחשב\u202e<b>x</b>';
    const long = 'n'.repeat(60);
    await show([pool('p1', 'docs', { member_list: [me, member('AAAAAAA-1', 'nas'), member('BBBBBBB-1', 'nas'), member('C', rtl), member('E', long)] })]);
    expect(screen.getAllByText('nas').map((e) => e.title)).toEqual(['nas (AAAAAAA)', 'nas (BBBBBBB)']);
    expect(screen.getByRole('button', { name: 'Icon for nas (BBBBBBB)' })).toBeInTheDocument();
    expect(screen.getByText(rtl).tagName).toBe('BDI');
    expect(screen.getByText(long)).toHaveAttribute('title', long);
    expect(screen.getByText('laptop')).toHaveAttribute('title', 'laptop (this device)');
  });
});

describe('icons', () => {
  const list = [me, member('D', 'desktop'), member('H', 'hub', { addresses: ['tcp://203.0.113.5:22000'] })];

  it('are guessed', async () => {
    await show([pool('p1', 'docs', { member_list: list })]);
    expect(['SELF', 'D', 'H'].map(icon)).toEqual([LAPTOP, DESKTOP, SERVER]);
  });

  it('can be picked, for that device ID', async () => {
    fake.settings.device_icons = { H: 'desktop', GONE: 'laptop' };
    await show([pool('p1', 'docs', { member_list: list })]);
    expect(icon('H')).toBe(DESKTOP);
    await fireEvent.click(screen.getByRole('button', { name: 'Icon for desktop' }));
    expect(screen.getAllByRole('menuitemradio').map((m) => [m.textContent!.trim(), m.getAttribute('aria-checked')]))
      .toEqual([['Laptop', 'false'], ['Desktop', 'true'], ['Server', 'false']]);
    await fireEvent.click(screen.getByRole('menuitemradio', { name: 'Laptop' }));
    await settle();
    expect(icon('D')).toBe(LAPTOP);
    expect(fake.settings).toMatchObject({ language: 'system', device_icons: { H: 'desktop', GONE: 'laptop', D: 'laptop' } });
  });

  it('stay as they were when saving fails', async () => {
    await show([pool('p1', 'docs', { member_list: list })]);
    fake.setSettings = async () => { throw { kind: 'internal', message: 'disk full', code: null }; };
    await fireEvent.click(screen.getByRole('button', { name: 'Icon for desktop' }));
    await fireEvent.click(screen.getByRole('menuitemradio', { name: 'Server' }));
    await settle();
    expect(icon('D')).toBe(DESKTOP);
    expect(screen.getByRole('alert')).toHaveTextContent('disk full');
  });

  it('are there without the shell\'s help too', async () => {
    fake.hasBattery = async () => { throw new Error('x'); };
    fake.getSettings = async () => { throw new Error('x'); };
    await show([pool('p1', 'docs', { member_list: list })]);
    expect(['SELF', 'D', 'H'].map(icon)).toEqual([DESKTOP, DESKTOP, SERVER]);
  });

  it('cannot be picked while this device\'s ID is not known', async () => {
    await show([pool('p1', 'docs', { member_list: undefined })]);
    expect(heads()).toEqual(['Pools', 'This device']);
    expect(screen.queryByRole('button')).toBeNull();
  });
});
