import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import PoolDetail from './PoolDetail.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';

const detail = {
  id: 'p1', name: 'projects', path: '/home/u/projects', status: 'member', open: true,
  members: 2, online: 1, state: 'idle', completion: 100, members_synced: 1, other_members: 1,
  member_list: [
    { device: 'SELF-ID', name: 'desktop', self: true, online: true, last_seen: null, completion: null, need_files: 0, need_bytes: 0, addresses: [], last_synced: null },
    { device: 'LAPTOP-ID', name: 'laptop', self: false, online: true, last_seen: null, completion: 100, need_files: 0, need_bytes: 0, addresses: [], last_synced: null },
  ],
  ignores: ['node_modules', '*.tmp'], conflicts: 0, conflict_files: 0, keep_versions_s: 604800,
};

function setup(extra: Record<string, (b: unknown, p: string) => unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/pools/p1': () => detail,
    'GET /v1/pools/p1/conflicts': () => ({ files: [], items: [] }),
    'GET /v1/pools/p1/ignores': () => ({ patterns: detail.ignores }),
    ...extra,
  });
  setIpc(fake);
  return fake;
}

// the page loads the pool and keeps it current
const renderSettings = () => render(PoolDetail, { props: { ref: 'p1', tab: 'settings' } });
const group = (title: string) => within(screen.getByRole('region', { name: title }));

describe('PoolSettings', () => {
  beforeEach(() => {
    _resetTopicsForTests();
    vi.clearAllMocks();
    connection.state = 'up';
    connection.apiLevel = 2;
  });

  // Final review I2 (spec §6): visible, but without actions while the daemon is down or too old.
  it('disables every action while the daemon is down or too old', async () => {
    setup();
    renderSettings();
    await screen.findByLabelText(t('ignores.label'));
    const names = [t('ignores.save'), t('poolsettings.saveKeep'), t('poolsettings.close'), 'Remove: laptop', t('poolsettings.leave')];
    const disabled = () => names.map((n) => (screen.getByRole('button', { name: n }) as HTMLButtonElement).disabled);
    expect(disabled()).toEqual(names.map(() => false));
    connection.state = 'down';
    await settle();
    expect(disabled()).toEqual(names.map(() => true));
    connection.state = 'up';
    connection.apiLevel = 1;
    await settle();
    expect(disabled()).toEqual(names.map(() => true));
  });

  it('shows the ignore patterns one per line', async () => {
    setup();
    renderSettings();
    const area = (await screen.findByLabelText(t('ignores.label'))) as HTMLTextAreaElement;
    expect(area.value).toBe('node_modules\n*.tmp');
  });

  it('saves the ignore list trimmed, without empty lines, via PUT', async () => {
    const fake = setup({ 'PUT /v1/pools/p1/ignores': (b) => b });
    renderSettings();
    const area = await screen.findByLabelText(t('ignores.label'));
    await fireEvent.input(area, { target: { value: ' build \n\n*.log\n' } });
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    await waitFor(() => expect(fake.calls.some((c) => c.method === 'PUT')).toBe(true));
    const put = fake.calls.find((c) => c.method === 'PUT')!;
    expect(put.path).toBe('/v1/pools/p1/ignores');
    expect(put.body).toEqual({ patterns: ['build', '*.log'] });
    expect(await screen.findByText(t('ignores.saved'))).toBeTruthy();
  });

  // From v0.8.1 on the daemon shows the lines without "(?d)" and stores what it needs; older ones show and store what they are told.
  it.each([
    ['shows the lines without "(?d)"', ['node_modules', 'build'], (l: string) => l.replace(/^\(\?d\)/, ''), ['node_modules', 'build', '*.log']],
    ['answers with "(?d)"', ['(?d)node_modules', '(?d)build'], (l: string) => l, ['(?d)node_modules', '(?d)build', '(?d)*.log']],
  ])('a daemon that %s: a line is added, the others go back as they came', async (_, lines, stored, after) => {
    let list = lines;
    const fake = setup({
      'GET /v1/pools/p1': () => ({ ...detail, ignores: list }),
      'GET /v1/pools/p1/ignores': () => ({ patterns: list }),
      'PUT /v1/pools/p1/ignores': (b) => ({ patterns: (list = (b as { patterns: string[] }).patterns.map(stored)) }),
    });
    renderSettings();
    const area = await screen.findByLabelText(t('ignores.label'));
    expect(area).toHaveValue(lines.join('\n'));
    await fireEvent.input(area, { target: { value: `${lines.join('\n')}\n(?d)*.log` } });
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    expect(await screen.findByText(t('ignores.saved'))).toBeInTheDocument();
    expect(fake.calls.find((c) => c.method === 'PUT')?.body).toEqual({ patterns: [...lines, '(?d)*.log'] });
    expect(area).toHaveValue(after.join('\n'));
    // nothing changed elsewhere: it can be saved again
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(fake.count('PUT', '/v1/pools/p1/ignores')).toBe(2);
  });

  it('shows a usage error from the daemon at the ignore field', async () => {
    setup({ 'PUT /v1/pools/p1/ignores': () => { throw { kind: 'usage', message: 'invalid pattern "["' }; } });
    renderSettings();
    await screen.findByLabelText(t('ignores.label'));
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    expect(await screen.findByText('invalid pattern "["')).toBeTruthy();
  });

  it('changes keep-versions in days', async () => {
    const fake = setup({ 'POST /v1/pools/p1/settings': () => ({ keep_versions_s: 1209600 }) });
    renderSettings();
    const days = (await screen.findByLabelText(t('poolsettings.keepVersionsDays'))) as HTMLInputElement;
    expect(days.value).toBe('7');
    await fireEvent.input(days, { target: { value: '14' } });
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/pools/p1/settings')?.body).toEqual({ keep_versions_s: 1209600 }));
  });

  it('closes an open pool', async () => {
    const fake = setup({ 'POST /v1/pools/p1/close': () => ({}) });
    renderSettings();
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.close') }));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/pools/p1/close')).toBe(true));
  });

  it('opens a closed pool', async () => {
    const fake = setup({ 'GET /v1/pools/p1': () => ({ ...detail, open: false }), 'POST /v1/pools/p1/open': () => ({}) });
    renderSettings();
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.open') }));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/pools/p1/open')).toBe(true));
  });

  it('asks before leaving and shows the note of the result', async () => {
    const fake = setup({ 'POST /v1/pools/p1/leave': () => ({ note: 'left without telling the others' }) });
    renderSettings();
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.leave') }));
    expect(fake.calls.some((c) => c.path.endsWith('/leave'))).toBe(false); // nothing sent before confirming
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.leaveConfirm') }));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/pools/p1/leave')).toBe(true));
    expect(await screen.findByText('left without telling the others')).toBeTruthy();
  });

  it('lists only other members for removal and asks before removing', async () => {
    const fake = setup({ 'POST /v1/pools/p1/remove': () => ({}) });
    renderSettings();
    expect(await screen.findByText('laptop')).toBeTruthy();
    expect(screen.queryAllByRole('button', { name: 'Remove: laptop' })).toHaveLength(1);
    await fireEvent.click(screen.getByRole('button', { name: 'Remove: laptop' }));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.removeConfirm') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/pools/p1/remove')?.body).toEqual({ device: 'LAPTOP-ID' }));
  });

  it('the keyboard goes on at the title after leaving or removing', async () => {
    setup({ 'POST /v1/pools/p1/remove': () => ({}), 'POST /v1/pools/p1/leave': () => ({}) });
    renderSettings();
    await fireEvent.click(await screen.findByRole('button', { name: 'Remove: laptop' }));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.removeConfirm') }));
    await settle();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('heading', { level: 2, name: 'Remove a device' })).toHaveFocus();
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.leave') }));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.leaveConfirm') }));
    await settle();
    expect(screen.getByRole('heading', { level: 1, name: 'projects' })).toHaveFocus();
  });

  it('sends leave only once on a double click', async () => {
    let resolve!: (v: unknown) => void;
    const fake = setup({ 'POST /v1/pools/p1/leave': () => new Promise((r) => (resolve = r)) });
    renderSettings();
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.leave') }));
    const ok = screen.getByRole('button', { name: t('poolsettings.leaveConfirm') });
    await fireEvent.click(ok);
    await fireEvent.click(ok);
    resolve({});
    await waitFor(() => expect(fake.calls.filter((c) => c.path.endsWith('/leave'))).toHaveLength(1));
  });

  it('rejects an empty keep-versions field without sending', async () => {
    const fake = setup({ 'POST /v1/pools/p1/settings': () => ({ keep_versions_s: 0 }) });
    renderSettings();
    const days = await screen.findByLabelText(t('poolsettings.keepVersionsDays'));
    await fireEvent.input(days, { target: { value: '  ' } });
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    expect(await screen.findByText(t('form.wholeNumber'))).toBeTruthy();
    expect(fake.calls.some((c) => c.path.endsWith('/settings'))).toBe(false);
  });

  it('takes the error back when the old number of days is saved again', async () => {
    setup();
    renderSettings();
    const days = await screen.findByLabelText(t('poolsettings.keepVersionsDays'));
    const save = () => fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    await fireEvent.input(days, { target: { value: '-1' } });
    await save();
    expect(await screen.findByText(t('form.wholeNumber'))).toBeInTheDocument();
    await fireEvent.input(days, { target: { value: '7' } });
    await save();
    expect(screen.queryByText(t('form.wholeNumber'))).toBeNull();
  });

  it('does not send keep-versions when the field was not edited', async () => {
    const fake = setup({ 'GET /v1/pools/p1': () => ({ ...detail, keep_versions_s: 129600 }) });
    renderSettings();
    await screen.findByLabelText(t('poolsettings.keepVersionsDays'));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
    expect(fake.calls.some((c) => c.path.endsWith('/settings'))).toBe(false);
  });

  it('keeps unsaved edits when open/close reloads the pool', async () => {
    setup({ 'POST /v1/pools/p1/close': () => ({}) });
    renderSettings();
    const area = (await screen.findByLabelText(t('ignores.label'))) as HTMLTextAreaElement;
    const days = screen.getByLabelText(t('poolsettings.keepVersionsDays')) as HTMLInputElement;
    await fireEvent.input(area, { target: { value: 'draft' } });
    await fireEvent.input(days, { target: { value: '3' } });
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.close') }));
    await settle();
    expect(area.value).toBe('draft');
    expect(days.value).toBe('3');
  });

  describe('what is changed elsewhere meanwhile', () => {
    const area = () => screen.getByLabelText(t('ignores.label')) as HTMLTextAreaElement;
    const days = () => screen.getByLabelText(t('poolsettings.keepVersionsDays')) as HTMLInputElement;
    const type = (text: string) => fireEvent.input(area(), { target: { value: text } });
    const save = async () => {
      await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
      await settle();
    };
    const poolsEvent = async () => {
      void reloadTopics(['pools']);
      await settle();
    };
    const { ignores: _, keep_versions_s: __, ...bare } = detail;

    it.each([[2, bare], [5, bare], [5, detail]])('a saved list and number stay until newer ones are there (API level %d)', async (level, listed) => {
      connection.apiLevel = level;
      const waiting: ((v: unknown) => void)[] = [];
      let slow = false;
      const fake = setup({
        'GET /v1/pools': () => [{ ...listed }],
        'GET /v1/pools/p1': () => (slow ? new Promise((yes) => waiting.push(yes)) : detail),
        'PUT /v1/pools/p1/ignores': (b) => b,
        'POST /v1/pools/p1/settings': (b) => b,
      });
      renderSettings();
      await settle();
      slow = true;
      void reloadTopics(['status']); // asked before the save, answered after it
      await settle();
      await type('build');
      await save();
      await fireEvent.input(days(), { target: { value: '3' } });
      await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.saveKeep') }));
      await settle();
      await poolsEvent();
      expect([area().value, days().value]).toEqual(['build', '3']);
      waiting.shift()!(detail);
      await settle();
      expect([area().value, days().value]).toEqual(['build', '3']);
      for (const answer of waiting) answer({ ...detail, ignores: ['build', 'more'], keep_versions_s: 4 * 86400 });
      fake.on('GET', '/v1/pools', () => [{ ...bare, ignores: ['build', 'more'], keep_versions_s: 4 * 86400 }]);
      await poolsEvent();
      expect([area().value, days().value]).toEqual(['build\nmore', '4']);
    });

    it('shows at once while the tab is open, without asking for the details', async () => {
      connection.apiLevel = 5;
      const fake = setup({ 'GET /v1/pools': () => [detail] });
      renderSettings();
      await settle();
      fake.on('GET', '/v1/pools', () => [{ ...detail, ignores: ['from-laptop'], keep_versions_s: 86400 }]);
      await poolsEvent();
      expect([area().value, days().value]).toEqual(['from-laptop', '1']);
      expect(fake.count('GET', '/v1/pools/p1')).toBe(1);
      fake.on('GET', '/v1/pools', () => [{ ...detail, ignores: undefined }]); // the log cannot be read right now
      await poolsEvent();
      expect(area().value).toBe('from-laptop');
    });

    it('is not overwritten silently, and the typed text stays', async () => {
      const fake = setup({ 'PUT /v1/pools/p1/ignores': (b) => b });
      renderSettings();
      await settle();
      await type('build');
      const theirs = { patterns: ['node_modules', '*.tmp', 'from-laptop'] };
      fake.on('GET', '/v1/pools/p1/ignores', theirs);
      await save();
      expect(fake.count('PUT', '/v1/pools/p1/ignores')).toBe(0);
      expect(area().value).toBe('build');
      const note = group('Ignored files').getByRole('alert');
      expect(note).toHaveTextContent('This list was changed elsewhere while you were typing. Nothing was saved.');
      expect(note).toHaveTextContent('node_modules *.tmp from-laptop');
      expect(screen.queryByText(t('ignores.saved'))).toBeNull();
      await fireEvent.click(within(note).getByRole('button', { name: 'Use this list' }));
      expect(area().value).toBe('node_modules\n*.tmp\nfrom-laptop');
      expect(area()).toHaveFocus();
      expect(screen.queryByRole('alert')).toBeNull();
      await save();
      expect(fake.calls.find((c) => c.method === 'PUT')!.body).toEqual(theirs);
    });

    it('after the note a second save is meant', async () => {
      const fake = setup({ 'PUT /v1/pools/p1/ignores': (b) => b });
      renderSettings();
      await settle();
      await type('build');
      fake.on('GET', '/v1/pools/p1/ignores', { patterns: ['from-laptop'] });
      await save();
      expect(fake.count('PUT', '/v1/pools/p1/ignores')).toBe(0);
      await save();
      expect(fake.calls.find((c) => c.method === 'PUT')!.body).toEqual({ patterns: ['build'] });
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('the open note follows the list, and "Use this list" takes the newest one', async () => {
      connection.apiLevel = 5;
      const fake = setup({ 'GET /v1/pools': () => [detail], 'PUT /v1/pools/p1/ignores': (b) => b });
      const listNow = (patterns: string[]) => {
        fake.on('GET', '/v1/pools/p1/ignores', { patterns });
        fake.on('GET', '/v1/pools', () => [{ ...detail, ignores: patterns }]);
      };
      renderSettings();
      await settle();
      await type('build');
      listNow(['from-laptop']);
      await save();
      await poolsEvent();
      listNow(['from-laptop', 'from-desktop']);
      await poolsEvent();
      const note = group('Ignored files').getByRole('alert');
      expect(note).toHaveTextContent('from-laptop from-desktop');
      expect(area().value).toBe('build');
      await fireEvent.click(within(note).getByRole('button', { name: 'Use this list' }));
      expect(area().value).toBe('from-laptop\nfrom-desktop');
      await save();
      expect(fake.calls.find((c) => c.method === 'PUT')!.body).toEqual({ patterns: ['from-laptop', 'from-desktop'] });
    });

    it('what was never known is not shown as empty and cannot be saved', async () => {
      connection.apiLevel = 5;
      const unknown = { ...detail, ignores: undefined, keep_versions_s: undefined };
      const fake = setup({ 'GET /v1/pools': () => [unknown], 'GET /v1/pools/p1': () => unknown });
      renderSettings();
      await settle();
      const buttons = () => [t('ignores.save'), t('poolsettings.saveKeep')].map((name) => screen.getByRole('button', { name }));
      expect(group('Ignored files').getByText('The list is not known right now.')).toBeInTheDocument();
      expect(group('Earlier versions on this device').getByText('The number is not known right now.')).toBeInTheDocument();
      for (const e of [area(), days(), ...buttons()]) expect(e).toBeDisabled();
      expect(area()).toHaveAccessibleDescription('The list is not known right now.');
      fake.on('GET', '/v1/pools', () => [detail]);
      await poolsEvent();
      expect([area().value, days().value]).toEqual(['node_modules\n*.tmp', '7']);
      for (const e of [area(), days(), ...buttons()]) expect(e).toBeEnabled();
      expect(screen.queryByText(/not known right now/)).toBeNull();
      fake.on('GET', '/v1/pools', () => [unknown]); // known once: the last list stays
      await poolsEvent();
      expect(area().value).toBe('node_modules\n*.tmp');
      expect(area()).toBeEnabled();
    });
  });

  it('every group has a title and a sentence, and leaving stands last', async () => {
    setup();
    renderSettings();
    await screen.findByLabelText(t('ignores.label'));
    const regions = within(screen.getByRole('tabpanel')).getAllByRole('region');
    expect(regions.map((r) => within(r).getByRole('heading', { level: 2 }).textContent)).toEqual(
      ['New devices', 'Ignored files', 'Earlier versions on this device', 'Remove a device', 'Leave pool']);
    for (const r of regions) expect(r.querySelector('h2 + p')?.textContent?.trim()).toMatch(/\.$/);
  });

  it('says "saved" and errors where the button is, and takes "saved" back with the next edit', async () => {
    let fail = false;
    setup({
      'PUT /v1/pools/p1/ignores': (b) => b,
      'POST /v1/pools/p1/close': () => { if (fail) throw { kind: 'internal', message: 'log is full' }; return {}; },
    });
    renderSettings();
    const area = await screen.findByLabelText(t('ignores.label'));
    await fireEvent.input(area, { target: { value: 'a' } });
    await fireEvent.click(screen.getByRole('button', { name: t('ignores.save') }));
    await settle();
    expect(group('Ignored files').getByRole('status')).toHaveTextContent('Ignore list saved.');
    await fireEvent.input(area, { target: { value: 'ab' } });
    expect(group('Ignored files').queryByText('Ignore list saved.')).toBeNull();
    fail = true;
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.close') }));
    await settle();
    expect(group('New devices').getByRole('alert')).toHaveTextContent('log is full');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('news keep a half-typed list and update an untouched field', async () => {
    let now = detail;
    setup({ 'GET /v1/pools/p1': () => now });
    renderSettings();
    const area = await screen.findByLabelText(t('ignores.label'));
    await fireEvent.input(area, { target: { value: 'draft' } });
    now = { ...detail, ignores: ['other'], keep_versions_s: 86400 };
    await reloadTopics('all');
    await settle();
    expect(area).toHaveValue('draft');
    expect(screen.getByLabelText(t('poolsettings.keepVersionsDays'))).toHaveValue(1);
  });

  it('what other devices change shows: the pool was closed elsewhere', async () => {
    let now = detail;
    setup({ 'GET /v1/pools/p1': () => now });
    renderSettings();
    await screen.findByRole('button', { name: t('poolsettings.close') });
    now = { ...detail, open: false };
    await reloadTopics(['pools']);
    await settle();
    expect(screen.getByRole('button', { name: t('poolsettings.open') })).toBeInTheDocument();
  });

  it('says that the pool was left also when it is gone from this device meanwhile', async () => {
    let gone = false;
    setup({
      'GET /v1/pools/p1': () => { if (gone) throw { kind: 'not_found', message: 'no pool "p1"' }; return detail; },
      'POST /v1/pools/p1/leave': () => { gone = true; return { note: 'left without telling the others' }; },
    });
    renderSettings();
    await fireEvent.click(await screen.findByRole('button', { name: t('poolsettings.leave') }));
    await fireEvent.click(screen.getByRole('button', { name: t('poolsettings.leaveConfirm') }));
    await reloadTopics('all');
    await settle();
    expect(screen.getByRole('heading', { level: 1, name: 'projects' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('This device left the pool.');
    expect(screen.getByText('left without telling the others')).toBeInTheDocument();
    expect(screen.queryByRole('tab')).toBeNull();
  });

  it('a pool this device is not a member of can only be left', async () => {
    setup({ 'GET /v1/pools/p1': () => ({ ...detail, status: 'rejected', member_list: [], ignores: [] }) });
    renderSettings();
    expect(await screen.findByRole('button', { name: t('poolsettings.leave') })).toBeEnabled();
    expect(screen.queryByLabelText(t('ignores.label'))).toBeNull();
    expect(screen.queryByRole('button', { name: t('poolsettings.close') })).toBeNull();
  });

  it('says that there are no others only when that is known and current', async () => {
    const alone = { ...detail, member_list: detail.member_list.slice(0, 1) as unknown };
    const fake = setup({ 'GET /v1/pools/p1': () => alone });
    renderSettings();
    expect(await screen.findByText('No other devices.')).toBeInTheDocument();
    connection.state = 'down';
    await settle();
    expect(group('Remove a device').queryByText('No other devices.')).toBeNull();
    expect(group('Remove a device').getByText('Unknown')).toBeInTheDocument();
    connection.state = 'up';
    fake.on('GET', '/v1/pools/p1', () => ({ ...alone, member_list: null }));
    await reloadTopics(['pools']);
    await settle();
    expect(group('Remove a device').queryByText('No other devices.')).toBeNull();
    fake.on('GET', '/v1/pools/p1', () => { throw { kind: 'internal', message: 'hiccup' }; });
    await reloadTopics(['pools']);
    await settle();
    expect(group('Remove a device').getByText('Unknown')).toBeInTheDocument();
  });
});
