import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import Notifications from './Notifications.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { expectReadableBanners } from '../test/banner';
import { CLEAR_AFTER_MS } from '../lib/clipboard';
import { formatDate, setLanguage, t } from '../lib/i18n/index.svelte';
import { _resetNeedsForTests, needs } from '../lib/needs.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';
import { initDesktop } from '../lib/desktop.svelte';
import { clearNotes, notes } from '../lib/stores/notes.svelte';

const status = (over: Record<string, unknown> = {}) => ({
  channels: [
    { name: 'ntfy', enabled: true, events: ['alarm', 'recovery'], target: 'https://ntfy.sh, topic file /home/u/.t', pending: 0, dropped: 0 },
    { name: 'mail', enabled: false, events: [], target: '', pending: 0, dropped: 0 },
    { name: 'kuma', enabled: false, events: ['state'], target: '', pending: 0, dropped: 0 },
  ],
  alarms: [
    { id: 'a1b2', key: 'backup:p1', severity: 'alarm', title: 'Backup of projects failing', text: 'borg: lock timeout', pool_id: 'p1', raised: '2026-10-10T08:00:00Z' },
    { id: 'c3d4', key: 'disk:/', severity: 'alarm', title: 'Low disk space on the hub', text: 'almost full', raised: '2026-10-10T07:00:00Z', on_hub: true, acked: '2026-10-10T07:30:00Z' },
  ],
  alarm_after_s: 21600, disk_min_free_pct: 10, remind_s: 0, stale: [],
  ...over,
});

const statusCalls = (fake: { calls: { path: string }[] }) => fake.calls.filter((c) => c.path === '/v1/notify/status').length;

/** The page with "Where messages go" open, and every channel in it. */
async function channelsTab() {
  const page = render(Notifications, { props: { tab: 'channels' } });
  await openChannels();
  return page;
}
async function openChannels() {
  for (const b of await screen.findAllByRole('button', { name: /^Change: / })) await fireEvent.click(b);
}

beforeEach(() => {
  _resetTopicsForTests();
  _resetNeedsForTests();
  clearNotes();
  connection.state = 'up';
  connection.apiLevel = 2;
});

describe('Notifications', () => {
  // Final review I2 (spec §6): alarms, general settings and channel forms
  it('disables every action while the daemon is down or too old', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    const page = render(Notifications);
    await screen.findByText('Backup of projects failing');
    const alarmButtons = () => [t('notify.ackAll'), t('notify.ack')].map((n) => (screen.getByRole('button', { name: n }) as HTMLButtonElement).disabled);
    expect(alarmButtons()).toEqual([false, false]);
    connection.state = 'down';
    await settle();
    expect(alarmButtons()).toEqual([true, true]);
    await page.rerender({ tab: 'channels' });
    await openChannels();
    const channelButtons = () => [
      ...screen.getAllByRole('button', { name: t('notify.saveChannel') }),
      ...screen.getAllByRole('button', { name: t('notify.test') }),
      screen.getByRole('button', { name: t('notify.generateTopic') }),
    ].map((b) => (b as HTMLButtonElement).disabled);
    expect(channelButtons().every(Boolean)).toBe(true);
    connection.state = 'up';
    await settle();
    expect(channelButtons().some(Boolean)).toBe(false);
    connection.apiLevel = 1;
    await settle();
    expect(channelButtons().every(Boolean)).toBe(true);
  });

  it('shows the start of an alarm\'s problem in local time (G13)', async () => {
    const st = status();
    const alarms = [{ ...st.alarms[0], since: '2026-10-10T07:45:00Z' }, st.alarms[1]];
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => ({ ...st, alarms }) }));
    render(Notifications);
    expect(await screen.findByText(`Problem since ${formatDate('2026-10-10T07:45:00Z')}: borg: lock timeout`)).toBeTruthy();
    expect(screen.getByText('almost full')).toBeTruthy(); // no start: the text alone
  });

  it('leads from a message to where its cause is solved, before "Acknowledge"', async () => {
    const one = (over: Record<string, unknown>) => ({ key: 'k', severity: 'alarm', text: '', raised: '2026-10-10T08:00:00Z', ...over });
    const alarms = [
      one({ id: '1', key: 'backup:p1:failing', title: 'Backup failing', pool_id: 'p1' }),
      one({ id: '2', key: 'pause:syncthing', title: 'Not started again' }),
      one({ id: '3', title: 'Folder gone', pool_id: 'p1', acked: '2026-10-10T09:00:00Z' }),
      one({ id: '4', title: 'Disk almost full', on_hub: true }),
      one({ id: '5', title: 'Not here', on_hub: true, pool_id: 'p9' }),
    ];
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status({ alarms }), 'GET /v1/pools': () => [{ id: 'p1', name: 'projects' }] });
    setIpc(fake);
    const page = render(Notifications);
    await screen.findByText('Backup failing');
    await settle();
    const row = (title: string) => screen.getByText(title).closest('li')!;
    const link = (title: string) => within(row(title)).queryByRole('link');
    expect(link('Backup failing')).toHaveTextContent('Go to Hub & backup');
    expect(link('Backup failing')).toHaveAttribute('href', '#/backup');
    expect(link('Backup failing')).toHaveAccessibleDescription(/Backup failing/);
    expect(link('Backup failing')!.nextElementSibling).toBe(within(row('Backup failing')).getByRole('button', { name: t('notify.ack') }));
    expect(link('Not started again')).toHaveAttribute('href', '#/');
    expect(link('Folder gone')).toHaveAttribute('href', '#/pool/p1'); // seen, but not solved
    expect(link('Disk almost full')).toBeNull();
    expect(link('Not here')).toBeNull();
    fake.on('GET', '/v1/notify/history', () => [one({ id: '6', key: 'backup:x', title: 'Over', resolved: '2026-10-10T09:00:00Z' })]);
    await page.rerender({ tab: 'earlier' });
    expect((await screen.findByText('Over')).closest('li')!.querySelector('a')).toBeNull();
  });

  it('lists active alarms newest first and marks hub alarms', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    render(Notifications);
    expect(await screen.findByText('Backup of projects failing')).toBeTruthy();
    const [first, second] = screen.getAllByRole('listitem');
    expect(first).toHaveTextContent(/On this device · reported Oct 10, 2026/);
    expect(second).toHaveTextContent(/On the hub · reported Oct 10, 2026/);
    expect(screen.getAllByRole('button', { name: t('notify.ack') })).toHaveLength(1); // the hub alarm is already acked
    const titles = screen.getAllByRole('listitem').map((li) => li.querySelector('strong')?.textContent);
    expect(titles).toEqual(['Backup of projects failing', 'Low disk space on the hub']);
  });

  it('sorts a newer alarm above an older one regardless of the daemon order', async () => {
    const a = status().alarms;
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ alarms: [a[1], a[0]] }) }));
    render(Notifications);
    await screen.findByText('Backup of projects failing');
    const titles = screen.getAllByRole('listitem').map((li) => li.querySelector('strong')?.textContent);
    expect(titles[0]).toBe('Backup of projects failing');
  });

  it('shows the hub\'s last known alarms while it cannot be asked, as the overview does', async () => {
    const hub = { ...status().alarms[1]!, acked: undefined };
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status({ alarms: [hub] }), 'GET /v1/pools': () => [] });
    setIpc(fake);
    const stop = await initDesktop();
    await settle();
    fake.on('GET', '/v1/notify/status', () => status({ alarms: [], hub_error: 'ssh: timeout' }));
    await reloadTopics(['alarms']);
    await settle();
    expect(needs.items.map((n) => [n.text, n.href])).toEqual([['On the hub: Low disk space on the hub', '/notifications']]);
    render(Notifications);
    await settle();
    const row = screen.getByText('Low disk space on the hub').closest('li')!;
    expect(row).toHaveTextContent('last known');
    expect(screen.queryByText(t('notify.noAlarms'))).toBeNull();
    expect(screen.queryByRole('button', { name: t('notify.ack') })).toBeNull();
    expect(screen.queryByRole('button', { name: t('notify.ackAll') })).toBeNull();
    // said once, above the list
    expect(screen.getAllByText('The hub cannot be reached right now.')).toHaveLength(1);
    expect(screen.getByTestId('hub-missing')).toHaveTextContent('Its messages here are the last known ones. They can be acknowledged once it answers again.');
    expect(screen.getByTestId('hub-missing')).toHaveTextContent('ssh: timeout');
    fake.on('GET', '/v1/notify/status', () => status({ alarms: [hub] }));
    await reloadTopics(['alarms']);
    await settle();
    expect(screen.getByRole('button', { name: t('notify.ack') })).toBeEnabled();
    expect(row).not.toHaveTextContent('last known');
    expect(screen.queryByTestId('hub-missing')).toBeNull();
    stop();
  });

  it('acknowledges one alarm and reloads', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/ack': () => ({ acked: 1 }) });
    setIpc(fake);
    render(Notifications);
    await fireEvent.click(await screen.findByRole('button', { name: t('notify.ack') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/notify/ack')?.body).toEqual({ id: 'a1b2' }));
    await waitFor(() => expect(statusCalls(fake)).toBe(2));
  });

  it('acknowledges all', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/ack': () => ({ acked: 1 }) });
    setIpc(fake);
    render(Notifications);
    await fireEvent.click(await screen.findByRole('button', { name: t('notify.ackAll') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/notify/ack')?.body).toEqual({ all: true }));
  });

  it('reloads when the alarms topic changes', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status() });
    setIpc(fake);
    render(Notifications);
    await screen.findByText('Backup of projects failing');
    expect(statusCalls(fake)).toBe(1);
    await reloadTopics(['alarms']);
    expect(statusCalls(fake)).toBe(2);
    await reloadTopics(['pools']);
    expect(statusCalls(fake)).toBe(2);
  });

  it('sends one alarms request per tick while the desktop glue runs too', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'GET /v1/pools': () => [] });
    setIpc(fake);
    const stop = await initDesktop({ hubRefreshMs: 3_600_000 });
    try {
      render(Notifications);
      await screen.findByText('Backup of projects failing');
      await settle();
      const before = statusCalls(fake);
      await reloadTopics(['alarms']);
      expect(statusCalls(fake)).toBe(before + 1);
    } finally {
      stop();
    }
  });

  it('fetches fresh alarms when the view opens while the desktop glue already holds the store', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'GET /v1/pools': () => [] });
    setIpc(fake);
    const stop = await initDesktop({ hubRefreshMs: 3_600_000 });
    try {
      await settle();
      const before = statusCalls(fake);
      render(Notifications);
      await screen.findByText('Backup of projects failing');
      expect(statusCalls(fake)).toBe(before + 1);
    } finally {
      stop();
    }
  });

  it('has the state of a channel in a text block of its own, for screen readers', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ channels: [{ name: 'mail', enabled: false, events: [], target: '', pending: 0, dropped: 0 }] }) }));
    render(Notifications, { props: { tab: 'channels' } });
    // WebKitGTK leaves a span next to the heading out of the accessibility tree
    expect((await screen.findByText(t('notify.channel.off'))).tagName).toBe('P');
  });

  it('shows config and hub errors', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ config_error: 'notify.json is invalid', hub_error: 'ssh: timeout' }) }));
    render(Notifications);
    expect(await screen.findByText('notify.json is invalid')).toBeTruthy();
    expectReadableBanners();
    expect(screen.getByTestId('hub-missing')).toHaveTextContent('Its messages are not listed here. ssh: timeout');
  });

  it('shows no stale alarms under an error after a failed reload', async () => {
    let fail = false;
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => { if (fail) throw { kind: 'internal', message: 'daemon hiccup' }; return status(); } }));
    render(Notifications);
    await screen.findByText('Backup of projects failing');
    fail = true;
    await reloadTopics(['alarms']);
    expect(await screen.findByText('daemon hiccup')).toBeTruthy();
    expect(screen.queryByText('Backup of projects failing')).toBeNull();
  });

  it('enables a channel', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    await fireEvent.click(await screen.findByLabelText('Send emails'));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body).toEqual({ channel: 'mail', enabled: true }));
  });

  it('puts the checkbox back when enabling fails', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status(),
      'POST /v1/notify/settings': () => { throw { kind: 'usage', message: 'mail host missing' }; } }));
    await channelsTab();
    const box = (await screen.findByLabelText('Send emails')) as HTMLInputElement;
    await fireEvent.click(box);
    expect(await screen.findByText('mail host missing')).toBeTruthy();
    expect(box.checked).toBe(false);
  });

  it('shows a generated ntfy topic once and copies it', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ topic: 'blackup-x7f3', status: status() }) });
    setIpc(fake);
    await channelsTab();
    await fireEvent.click(await screen.findByRole('button', { name: t('notify.generateTopic') }));
    expect(await screen.findByText('blackup-x7f3')).toBeTruthy();
    expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body).toEqual({ channel: 'ntfy', generate_topic: true });
    await fireEvent.click(screen.getByRole('button', { name: t('notify.copy') }));
    expect(fake.writeClipboard).toHaveBeenCalledWith('blackup-x7f3');
  });

  // Who knows the topic can read the messages.
  it('treats the topic as a secret: the clipboard is cleared, and closing the form forgets it', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ topic: 'blackup-x7f3', status: status() }) });
    setIpc(fake);
    await channelsTab();
    await fireEvent.click(await screen.findByRole('button', { name: t('notify.generateTopic') }));
    await screen.findByText('blackup-x7f3');
    vi.useFakeTimers();
    try {
      await fireEvent.click(screen.getByRole('button', { name: t('notify.copy') }));
      await vi.advanceTimersByTimeAsync(0);
      expect(screen.getByText('Copied. The clipboard is cleared in 60 seconds.')).toBeInTheDocument();
      expect(fake.clipboard).toBe('blackup-x7f3');
      await vi.advanceTimersByTimeAsync(CLEAR_AFTER_MS);
      expect(fake.clipboard).toBe('');
      expect(screen.queryByText('Copied. The clipboard is cleared in 60 seconds.')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
    const change = screen.getByTestId('channel-change-ntfy');
    await fireEvent.click(change);
    await fireEvent.click(change);
    expect(screen.queryByText('blackup-x7f3')).toBeNull();
  });

  it('sends only the filled fields of a mail channel; tls only when chosen', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    const mail = (await screen.findByRole('heading', { name: 'Email' })).closest('section')!;
    const within = (label: string) => mail.querySelector(`[id="mail-${label}"]`) as HTMLInputElement;
    await fireEvent.input(within('host'), { target: { value: 'smtp.example.org' } });
    await fireEvent.input(within('port'), { target: { value: '587' } });
    await fireEvent.input(within('to'), { target: { value: 'a@x.org, b@x.org' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(true));
    const body = fake.calls.find((c) => c.path === '/v1/notify/settings')!.body as Record<string, unknown>;
    expect(body).toEqual({ channel: 'mail', host: 'smtp.example.org', port: 587, to: ['a@x.org', 'b@x.org'] });
    expect('tls' in body).toBe(false);
  });

  it('sends tls once it is chosen', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    const mail = (await screen.findByRole('heading', { name: 'Email' })).closest('section')!;
    await fireEvent.change(mail.querySelector('select') as HTMLSelectElement, { target: { value: 'tls' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(true));
    expect((fake.calls.find((c) => c.path === '/v1/notify/settings')!.body as Record<string, unknown>).tls).toBe('tls');
  });

  it('rejects a bad port instead of sending 0', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    const mail = (await screen.findByRole('heading', { name: 'Email' })).closest('section')!;
    await fireEvent.input(mail.querySelector('[id="mail-port"]') as HTMLInputElement, { target: { value: 'abc' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    expect(await screen.findByText(t('form.wholeNumber'))).toBeTruthy();
    expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(false);
  });

  it('keeps typed channel fields when the status reloads', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    await channelsTab();
    const field = (await screen.findByLabelText(t('notify.field.host'))) as HTMLInputElement;
    await fireEvent.input(field, { target: { value: 'smtp.example.org' } });
    await reloadTopics(['alarms']);
    await settle();
    expect((screen.getByLabelText(t('notify.field.host')) as HTMLInputElement).value).toBe('smtp.example.org');
  });

  it('never has a password or token input', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    const { container } = await channelsTab();
    await screen.findByLabelText(t('notify.field.host'));
    expect(container.querySelector('input[type="password"]')).toBeNull();
  });

  it('saves the general settings; an empty number is refused', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    const disk = (await screen.findByLabelText(t('notify.field.disk_min_free_pct'))) as HTMLInputElement;
    expect(disk.value).toBe('10');
    expect((screen.getByLabelText(t('notify.field.alarm_after_s')) as HTMLInputElement).value).toBe('6h');
    await fireEvent.input(disk, { target: { value: '' } });
    const save = screen.getByTestId('general-save');
    await fireEvent.click(save);
    expect(await screen.findByText(t('form.wholeNumber'))).toBeTruthy();
    expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(false);
    await fireEvent.input(disk, { target: { value: '15' } });
    await fireEvent.input(screen.getByLabelText(t('notify.field.remind_s')), { target: { value: '1d' } });
    await fireEvent.click(save);
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body)
      .toEqual({ alarm_after_s: 21600, disk_min_free_pct: 15, remind_s: 86400 }));
  });

  it('sends a test only once at a time and shows the result', async () => {
    let resolve!: (v: unknown) => void;
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/test': () => new Promise((r) => (resolve = r)) });
    setIpc(fake);
    await channelsTab();
    const btn = (await screen.findAllByRole('button', { name: t('notify.test') }))[0]!;
    await fireEvent.click(btn);
    await fireEvent.click(btn);
    resolve([{ channel: 'ntfy', ok: false, error: '403 forbidden' }]);
    expect(await screen.findByText('403 forbidden')).toBeTruthy();
    expect(fake.calls.filter((c) => c.path === '/v1/notify/test')).toHaveLength(1);
  });

  it('shows the history including resolved alarms', async () => {
    setIpc(makeFakeIpc({
      'GET /v1/notify/status': () => status({ alarms: [] }),
      'GET /v1/notify/history': () => [{ id: 'e5f6', key: 'k', severity: 'alarm', title: 'Old problem', text: '', raised: '2026-10-01T00:00:00Z', resolved: '2026-10-02T00:00:00Z' }],
    }));
    const page = render(Notifications);
    expect(await screen.findByText(t('notify.noAlarms'))).toBeTruthy();
    await page.rerender({ tab: 'earlier' });
    expect(await screen.findByText('Old problem')).toBeTruthy();
  });

  it('sends events only when the user changed them', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    const ntfy = (await screen.findByRole('heading', { name: 'Phone (ntfy)' })).closest('section')!;
    const hint = ntfy.querySelector('input[value="hint"]') as HTMLInputElement;
    await fireEvent.click(hint);
    await fireEvent.click(screen.getByTestId('channel-save-ntfy'));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body)
      .toEqual({ channel: 'ntfy', events: ['alarm', 'recovery', 'hint'] }));
  });

  it('keeps typed input and the generated topic through a failed reload and recovery', async () => {
    let fail = false;
    setIpc(makeFakeIpc({
      'GET /v1/notify/status': () => { if (fail) throw { kind: 'internal', message: 'daemon hiccup' }; return status(); },
      'POST /v1/notify/settings': () => ({ topic: 'blackup-x7f3', status: status() }),
    }));
    await channelsTab();
    await fireEvent.input(await screen.findByLabelText(t('notify.field.host')), { target: { value: 'smtp.example.org' } });
    await fireEvent.click(await screen.findByRole('button', { name: t('notify.generateTopic') }));
    await screen.findByText('blackup-x7f3');
    fail = true;
    await reloadTopics(['alarms']);
    expect(await screen.findByText('daemon hiccup')).toBeTruthy();
    expect((screen.getByLabelText(t('notify.field.host')) as HTMLInputElement).value).toBe('smtp.example.org');
    expect(screen.getByText('blackup-x7f3')).toBeTruthy();
    expect((screen.getByTestId('channel-save-mail') as HTMLButtonElement).disabled).toBe(true);
    fail = false;
    await reloadTopics(['alarms']);
    await waitFor(() => expect(screen.queryByText('daemon hiccup')).toBeNull());
    expect((screen.getByLabelText(t('notify.field.host')) as HTMLInputElement).value).toBe('smtp.example.org');
    expect(screen.getByText('blackup-x7f3')).toBeTruthy();
    expect((screen.getByTestId('channel-save-mail') as HTMLButtonElement).disabled).toBe(false);
  });

  it('change, save, revert, save: the second save sends the reverted events', async () => {
    let ntfyEvents = ['alarm', 'recovery'];
    const st = () => { const s = status(); s.channels[0]!.events = ntfyEvents; return s; };
    const fake = makeFakeIpc({
      'GET /v1/notify/status': () => st(),
      'POST /v1/notify/settings': (b: unknown) => { ntfyEvents = (b as { events: string[] }).events; return { status: st() }; },
    });
    setIpc(fake);
    await channelsTab();
    const ntfy = (await screen.findByRole('heading', { name: 'Phone (ntfy)' })).closest('section')!;
    const box = ntfy.querySelector('input[value="hint"]') as HTMLInputElement;
    await fireEvent.click(box);
    await fireEvent.click(screen.getByTestId('channel-save-ntfy'));
    await waitFor(() => expect(fake.calls.filter((c) => c.path === '/v1/notify/settings')).toHaveLength(1));
    await waitFor(() => expect(statusCalls(fake)).toBe(2));
    await fireEvent.click(box);
    await fireEvent.click(screen.getByTestId('channel-save-ntfy'));
    await waitFor(() => expect(fake.calls.filter((c) => c.path === '/v1/notify/settings')).toHaveLength(2));
    expect(fake.calls.filter((c) => c.path === '/v1/notify/settings')[1]!.body).toEqual({ channel: 'ntfy', events: ['alarm', 'recovery'] });
  });

  it('shows the normalised value after saving a general field typed in another unit', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    await channelsTab();
    const after = (await screen.findByLabelText(t('notify.field.alarm_after_s'))) as HTMLInputElement;
    await fireEvent.input(after, { target: { value: '360m' } });
    await fireEvent.click(screen.getByTestId('general-save'));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(true));
    await waitFor(() => expect(after.value).toBe('6h'));
  });

  it('untouched general fields follow a reload, edited ones keep their input', async () => {
    let remind = 0;
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ remind_s: remind }) }));
    await channelsTab();
    await fireEvent.input(await screen.findByLabelText(t('notify.field.disk_min_free_pct')), { target: { value: '25' } });
    remind = 3600;
    await reloadTopics(['alarms']);
    await waitFor(() => expect((screen.getByLabelText(t('notify.field.remind_s')) as HTMLInputElement).value).toBe('1h'));
    expect((screen.getByLabelText(t('notify.field.disk_min_free_pct')) as HTMLInputElement).value).toBe('25');
  });
});

const alarm = (over: Record<string, unknown> = {}) => ({ id: 'a1', key: 'k', severity: 'alarm', title: 'Something is wrong', text: '', raised: '2026-10-10T08:00:00Z', ...over });
const hint = (over: Record<string, unknown> = {}) => alarm({ id: 'h1', key: 'stale:LAP', severity: 'hint', title: 'laptop has not been seen for over 14 days', text: 'last seen 15 days ago', ...over });
const withAlarms = (alarms: unknown[], over: Record<string, unknown> = {}) => makeFakeIpc({ 'GET /v1/notify/status': () => status({ alarms, ...over }) });

describe('Messages: tabs', () => {
  it('each has its address, and the panel is named by the open one', async () => {
    setIpc(withAlarms([]));
    const page = render(Notifications);
    expect(screen.getAllByRole('tab').map((x) => [x.textContent, x.getAttribute('href')])).toEqual([
      ['Now', '#/notifications'], ['Earlier', '#/notifications/earlier'], ['Where messages go', '#/notifications/channels'],
    ]);
    expect(screen.getByRole('tabpanel', { name: 'Now' })).toBeInTheDocument();
    await page.rerender({ tab: 'channels' });
    expect(screen.getByRole('tab', { selected: true })).toHaveTextContent('Where messages go');
    expect(screen.getByRole('tabpanel', { name: 'Where messages go' })).toBeInTheDocument();
  });

  it('half-typed settings and open channels survive another tab', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'GET /v1/notify/history': () => [] }));
    const page = await channelsTab();
    await fireEvent.input(screen.getByLabelText(t('notify.field.host')), { target: { value: 'smtp.example.org' } });
    await fireEvent.input(screen.getByLabelText(t('notify.field.disk_min_free_pct')), { target: { value: '25' } });
    await page.rerender({ tab: 'earlier' });
    await settle();
    expect(screen.queryByRole('textbox')).toBeNull();
    await page.rerender({ tab: 'channels' });
    expect(screen.getByRole('textbox', { name: t('notify.field.host') })).toHaveValue('smtp.example.org');
    expect(screen.getByRole('textbox', { name: t('notify.field.disk_min_free_pct') })).toHaveValue('25');
  });
});

describe('Messages: now', () => {
  it('sets hints apart from alarms; both can be acknowledged', async () => {
    const fake = withAlarms([hint({ since: '2026-09-25T08:00:00Z' }), alarm()]);
    fake.on('POST', '/v1/notify/ack', { acked: 1 });
    setIpc(fake);
    render(Notifications);
    const alarms = await screen.findByRole('region', { name: 'Alarms' });
    const hints = screen.getByRole('region', { name: 'Hints' });
    expect(alarms).toHaveTextContent('Something is wrong');
    expect(alarms).not.toHaveTextContent('laptop');
    expect(hints).toHaveTextContent(`Last seen ${formatDate('2026-09-25T08:00:00Z')}`);
    await fireEvent.click(within(hints).getByRole('button', { name: 'Acknowledge' }));
    await settle();
    expect(fake.calls.find((c) => c.path === '/v1/notify/ack')?.body).toEqual({ id: 'h1' });
  });

  it('counts what is open as the sidebar does: neither hints nor what is acknowledged', async () => {
    const list = [alarm({ on_hub: true }), alarm({ id: 'a2', acked: '2026-10-10T09:00:00Z', on_hub: true, raised: '2026-10-11T08:00:00Z' }), hint({ on_hub: true })];
    setIpc(withAlarms(list));
    render(Notifications);
    const alarms = await screen.findByRole('region', { name: 'Alarms' });
    expect(within(alarms).getAllByRole('button', { name: 'Acknowledge' })).toHaveLength(needs.unacked);
    expect(needs.unacked).toBe(1);
    // what is open stands first, although the other one is newer
    expect(within(alarms).getAllByRole('listitem').map((li) => li.textContent?.includes('acknowledged'))).toEqual([false, true]);
  });

  it('says "Nothing to report." only when connected and loaded', async () => {
    connection.state = 'connecting';
    let answer: (v: unknown) => void = () => {};
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => new Promise((r) => (answer = r)) }));
    render(Notifications);
    const panel = screen.getByRole('tabpanel');
    expect(panel).not.toHaveTextContent('Nothing to report.');
    connection.state = 'up';
    void reloadTopics('all');
    await settle();
    expect(panel).toHaveTextContent('Loading…');
    answer(status({ alarms: [] }));
    await settle();
    expect(panel).toHaveTextContent('Nothing to report.');
    connection.state = 'down';
    await settle();
    expect(panel).not.toHaveTextContent('Nothing to report.');
    expect(panel).toHaveTextContent('Unknown');
    // back again: the old answer says nothing about now
    connection.state = 'up';
    await settle();
    expect(panel).not.toHaveTextContent('Nothing to report.');
    void reloadTopics('all');
    await settle();
    expect(panel).not.toHaveTextContent('Nothing to report.');
    answer(status({ alarms: [] }));
    await settle();
    expect(panel).toHaveTextContent('Nothing to report.');
    // the regular refresh does not make it flicker
    void reloadTopics(['alarms']);
    await settle();
    expect(panel).toHaveTextContent('Nothing to report.');
  });

  it('claims nothing about a hub it could not ask', async () => {
    setIpc(withAlarms([], { hub_error: 'ssh: timeout' }));
    render(Notifications);
    expect(await screen.findByText('This device has nothing to report.')).toBeInTheDocument();
    expect(screen.queryByText('Nothing to report.')).toBeNull();
    expect(screen.getByTestId('hub-missing')).toBeInTheDocument();
  });

  it('marks the list as last known without a connection', async () => {
    setIpc(withAlarms([alarm()]));
    render(Notifications);
    await screen.findByText('Something is wrong');
    expect(screen.queryByTestId('last-known')).toBeNull();
    connection.state = 'down';
    await settle();
    expect(screen.getByTestId('last-known')).toHaveTextContent('Last known, from before the connection was lost.');
  });

  it('shows a failed acknowledgement at its message and goes on in the list', async () => {
    const fake = withAlarms([alarm(), alarm({ id: 'b2', title: 'Another one', raised: '2026-10-09T08:00:00Z' })]);
    fake.fail('POST', '/v1/notify/ack', { kind: 'internal', message: 'disk full', code: null });
    setIpc(fake);
    render(Notifications);
    const row = (await screen.findByText('Another one')).closest('li')!;
    const button = within(row).getByRole('button', { name: 'Acknowledge' });
    expect(button).toHaveAccessibleDescription(/Another one/);
    button.focus();
    await fireEvent.click(button);
    await settle();
    expect(within(row).getByRole('alert')).toHaveTextContent('disk full');
    fake.on('POST', '/v1/notify/ack', { acked: 1 });
    fake.on('GET', '/v1/notify/status', status({ alarms: [alarm()] }));
    await fireEvent.click(button);
    await settle();
    expect(screen.queryByText('Another one')).toBeNull();
    expect(screen.queryByText('disk full')).toBeNull();
    expect(screen.getByRole('tabpanel')).toHaveFocus(); // the button is gone
  });

  it('can be asked again after a failure', async () => {
    const fake = makeFakeIpc().fail('GET', '/v1/notify/status', { kind: 'internal', message: 'hiccup', code: null });
    setIpc(fake);
    render(Notifications);
    await screen.findByText('hiccup');
    expect(screen.queryByText('Nothing to report.')).toBeNull();
    fake.on('GET', '/v1/notify/status', status({ alarms: [] }));
    await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Nothing to report.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('a message without a title gets a readable one, not its key', async () => {
    setIpc(withAlarms([alarm({ key: 'quota:future', title: '' })]));
    render(Notifications);
    const row = await screen.findByRole('listitem');
    expect(row).toHaveTextContent('Something needs you');
    expect(row).not.toHaveTextContent('quota');
  });

  it('reads well for the alarms of a pause', async () => {
    const since = '2026-10-09T08:00:00Z';
    setIpc(withAlarms([
      alarm({ key: 'pause:device', title: 'Syncing on desktop has been paused for over 24 hours', text: "Resume it in blackup or with 'blackup resume'.", since }),
      alarm({ id: 'a2', key: 'pause:syncthing', title: 'Syncing on desktop has not started again after a pause', text: "Syncthing does not run, so nothing is synced. See 'blackup status'.", since, raised: '2026-10-09T08:10:00Z' }),
    ]));
    render(Notifications);
    const [long, stuck] = await screen.findAllByRole('listitem');
    expect(long).toHaveTextContent(`Paused since ${formatDate(since)}. Resume it in blackup or with 'blackup resume'.`);
    expect(stuck).toHaveTextContent(`Problem since ${formatDate(since)}: Syncthing does not run, so nothing is synced.`);
  });

  it('isolates titles and texts', async () => {
    setIpc(withAlarms([alarm({ title: '\u05de\u05d7\u05e9\u05d1', text: '\u05d3\u05e0\u05d4' })]));
    render(Notifications);
    const row = await screen.findByRole('listitem');
    expect([...row.querySelectorAll('bdi')].map((b) => b.textContent)).toEqual(['\u05de\u05d7\u05e9\u05d1', '\u05d3\u05e0\u05d4']);
  });
});

describe('Messages: files that were kept', () => {
  const folder = '/home/u/docs/.stversions/.blackup-ignored/20261231-120000';
  const kept = (over: Record<string, unknown> = {}, args: Record<string, string> = {}) => hint({
    id: 'k1', key: 'ignored:p1', pool_id: 'p1', title: 'Files of docs that are not synced were kept', text: `daemon text: ${folder}.`,
    code: 'ignored-kept', args: { folder, more: '0', path: 'House', pool: 'docs', until: '2027-01-07T12:00:00Z', ...args }, ...over,
  });
  const button = () => screen.queryByTestId('open-folder');

  it('says where they are, and "Open folder" opens exactly that', async () => {
    const odd = '/home/u/do\u202Ecs/.stversions/.blackup-ignored/20261231-120000';
    const fake = withAlarms([kept({}, { folder: odd })]);
    setIpc(fake);
    render(Notifications);
    const row = await screen.findByRole('listitem');
    expect(row).toHaveTextContent('"House" was deleted or renamed on another device.');
    expect(within(row).getByText('/home/u/do<U+202E>cs/.stversions/.blackup-ignored/20261231-120000')).toBeInTheDocument();
    expect(button()).toHaveTextContent('Open folder');
    await fireEvent.click(button()!);
    await settle();
    expect(fake.openedFolders).toEqual([odd]);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('is in German', async () => {
    setLanguage('de', '');
    try {
      setIpc(withAlarms([kept()]));
      render(Notifications);
      const row = await screen.findByRole('listitem');
      expect(row).toHaveTextContent('Nicht synchronisierte Dateien von docs wurden aufbewahrt');
      expect(row).toHaveTextContent('«House» wurde auf einem anderen Gerät gelöscht oder umbenannt.');
      expect(button()).toHaveTextContent('Ordner öffnen');
    } finally {
      setLanguage('en', '');
    }
  });

  it('on the hub: the path as text and no button', async () => {
    setIpc(withAlarms([kept({ on_hub: true })]));
    render(Notifications);
    const row = await screen.findByRole('listitem');
    expect(row).toHaveTextContent('They are kept on the hub until');
    expect(within(row).getByText(folder)).toBeInTheDocument();
    expect(button()).toBeNull();
  });

  it('of an older daemon: its own words and no button', async () => {
    setIpc(withAlarms([kept({ code: undefined, args: undefined })]));
    render(Notifications);
    const row = await screen.findByRole('listitem');
    expect(row).toHaveTextContent(`daemon text: ${folder}.`);
    expect(button()).toBeNull();
  });

  it('under "Earlier" neither the path nor the button is left', async () => {
    const old = kept({ resolved: '2027-01-03T00:00:00Z' });
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ alarms: [] }), 'GET /v1/notify/history': () => [old] }));
    render(Notifications, { props: { tab: 'earlier' } });
    const row = await screen.findByRole('listitem');
    expect(row).toHaveTextContent('Files that are not synced were in it.');
    expect(row).not.toHaveTextContent(/are kept|\.stversions/);
    expect(button()).toBeNull();
  });

  it('opens it once, however often it is clicked meanwhile, and keeps the focus', async () => {
    const fake = withAlarms([kept(), kept({ id: 'k2', key: 'ignored:p2' }, { folder: `${folder}2` })]);
    const asked: string[] = [];
    let done = () => {};
    fake.openKeptFolder = (path) => {
      asked.push(path);
      return new Promise((r) => { done = r; });
    };
    setIpc(fake);
    render(Notifications);
    const [one, two] = await screen.findAllByTestId('open-folder') as [HTMLElement, HTMLElement];
    const first = one.closest('li')!.textContent!.includes(`${folder}2`) ? `${folder}2` : folder;
    one.focus();
    for (const b of [one, one, two]) await fireEvent.click(b);
    expect(asked).toEqual([first]);
    expect(one).toHaveAttribute('aria-busy', 'true');
    expect(two).toHaveAttribute('aria-disabled', 'true');
    expect(one).toHaveFocus();
    done();
    await settle();
    expect(one).toHaveFocus();
    await fireEvent.click(two);
    expect(asked).toHaveLength(2);
    done();
    await settle();
  });

  it('says at the message why the folder does not open', async () => {
    const fake = withAlarms([kept()]);
    setIpc(fake);
    render(Notifications);
    await screen.findByRole('listitem');
    const says = async (error: unknown) => {
      fake.openError = error as never;
      await fireEvent.click(button()!);
      return (await within(screen.getByRole('listitem')).findByRole('alert')).textContent;
    };
    expect(await says({ kind: 'not_found', message: 'x', code: 'folder_gone' })).toBe('The folder is not there any more.');
    expect(await says({ kind: 'refused', message: 'x', code: 'folder_refused' })).toBe('blackup does not open this folder: it is not one with files it has kept.');
    expect(await says({ kind: 'internal', message: 'no program', code: null })).toBe('The folder could not be opened: no program');
    // in a plain browser there is no such command
    expect(await says(new TypeError('no shell'))).toBe('The folder could not be opened: no shell');
    fake.openError = null;
    await fireEvent.click(button()!);
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

it('a channel without a target says so in the language of the window', async () => {
  const channels = [
    { name: 'ntfy', enabled: false, events: [], target: 'https://ntfy.sh (no topic yet)', pending: 0, dropped: 0 },
    { name: 'mail', enabled: false, events: [], target: 'not set up', pending: 0, dropped: 0 },
  ];
  setLanguage('de', '');
  try {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ channels, target_codes: { ntfy: 'no-topic', mail: 'not-set-up' } }) }));
    render(Notifications, { props: { tab: 'channels' } });
    expect(await screen.findByText('https://ntfy.sh (noch kein Topic)')).toBeInTheDocument();
    expect(screen.getByText('nicht eingerichtet')).toBeInTheDocument();
  } finally {
    setLanguage('en', '');
  }
});

describe('Messages: earlier', () => {
  const over = { resolved: '2026-10-02T00:00:00Z', raised: '2026-10-01T00:00:00Z' };
  const old = [alarm({ ...over, title: 'Old problem', text: 'lock timeout', on_hub: true }), hint({ ...over, title: 'Old hint' }), alarm({ id: 'x', title: 'Still going on' })];

  it('lists what is over, with where, when and what', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'GET /v1/notify/history': () => old }));
    render(Notifications, { props: { tab: 'earlier' } });
    const rows = await screen.findAllByRole('listitem');
    expect(rows).toHaveLength(2); // what is not over is under "Now"
    expect(rows[0]).toHaveTextContent(`On the hub · reported ${formatDate(over.raised)} · resolved ${formatDate(over.resolved)}`);
    expect(rows[0]).toHaveTextContent('lock timeout');
    expect(rows[1]).toHaveTextContent('Hint · On this device');
  });

  it('asks for them only when the tab is open', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'GET /v1/notify/history': () => [] });
    setIpc(fake);
    const page = render(Notifications);
    await settle();
    expect(fake.count('GET', '/v1/notify/history')).toBe(0);
    await page.rerender({ tab: 'earlier' });
    expect(await screen.findByText('No earlier messages.')).toBeInTheDocument();
    connection.state = 'down';
    await settle();
    expect(screen.queryByText('No earlier messages.')).toBeNull();
  });

  it('says once that the hub could not be asked, here and not in the bar for notes', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status({ hub_error: 'ssh: timeout' }), 'GET /v1/notify/history': () => [] });
    fake.notesFor.set('GET /v1/notify/history', ['alarms of the hub not listed: ssh: timeout']);
    setIpc(fake);
    render(Notifications, { props: { tab: 'earlier' } });
    expect(await screen.findByText('No earlier messages of this device.')).toBeInTheDocument();
    expect(screen.getAllByText('The hub cannot be reached right now.')).toHaveLength(1);
    expect(screen.getByTestId('hub-missing')).toHaveTextContent('Its messages are not listed here. ssh: timeout');
    expect(notes.list).toEqual([]);
  });

  it('can be asked again after a failure', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status() }).fail('GET', '/v1/notify/history', { kind: 'internal', message: 'hiccup', code: null });
    setIpc(fake);
    render(Notifications, { props: { tab: 'earlier' } });
    await screen.findByText('hiccup');
    fake.on('GET', '/v1/notify/history', old);
    await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Old problem')).toBeInTheDocument();
  });
});

describe('Messages: where they go', () => {
  const withSettings = (channels: unknown[], answer: (b: unknown) => unknown = () => ({ status: status() })) =>
    makeFakeIpc({ 'GET /v1/notify/status': () => status({ channels }), 'POST /v1/notify/settings': answer });
  const ch = (over: Record<string, unknown>) => ({ name: 'mail', enabled: true, events: ['alarm'], target: 'smtp.example.org:587 (starttls)', pending: 0, dropped: 0, ...over });

  it('names each channel and its state; the settings open on demand', async () => {
    setIpc(withSettings([ch({}), ch({ name: 'ntfy', enabled: false }), ch({ name: 'kuma', events: ['state'], problem: 'cannot read /home/u/.push' })]));
    render(Notifications, { props: { tab: 'channels' } });
    expect(await screen.findByRole('region', { name: 'Email' })).toHaveTextContent('On');
    expect(screen.getByRole('region', { name: 'Phone (ntfy)' })).toHaveTextContent('Off');
    const monitor = screen.getByRole('region', { name: 'Monitor (Uptime Kuma)' });
    expect(monitor).toHaveTextContent('Not working');
    expect(monitor).toHaveTextContent('cannot read /home/u/.push');
    const change = screen.getByRole('button', { name: 'Change: Email' });
    expect(change).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('textbox', { name: t('notify.field.host') })).toBeNull();
    await fireEvent.click(change);
    expect(change).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: t('notify.field.host') })).toBeInTheDocument();
    connection.state = 'down';
    await settle();
    expect(monitor).toHaveTextContent('Unknown');
    expect(monitor).not.toHaveTextContent('Not working');
    expect(screen.getByRole('checkbox', { name: 'Send emails' })).toBeDisabled();
  });

  it('an error from before the last success is no longer a problem, but still told', async () => {
    const failed = { last_error: '451 try later', last_error_at: '2026-10-10T08:00:00Z' };
    const fake = withSettings([ch({ ...failed, last_ok: '2026-10-10T09:00:00Z' })]);
    setIpc(fake);
    render(Notifications, { props: { tab: 'channels' } });
    const mail = await screen.findByRole('region', { name: 'Email' });
    expect(mail).toHaveTextContent('451 try later');
    expect(mail).not.toHaveTextContent('Not working');
    fake.on('GET', '/v1/notify/status', status({ channels: [ch(failed)] }));
    await reloadTopics(['alarms']);
    await settle();
    expect(mail).toHaveTextContent('Not working');
  });

  it('empties the fields once they are saved, and says when something is not', async () => {
    let fail = true;
    const fake = withSettings([ch({})], () => { if (fail) throw { kind: 'usage', message: 'no such file' }; return { status: status() }; });
    setIpc(fake);
    await channelsTab();
    const mail = screen.getByRole('region', { name: 'Email' });
    const field = screen.getByLabelText(t('notify.field.password_file'));
    await fireEvent.input(field, { target: { value: '/home/u/.pw' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    expect(await screen.findByText('no such file')).toBeInTheDocument();
    expect(field).toHaveValue('/home/u/.pw');
    await fireEvent.click(screen.getByRole('button', { name: 'Change: Email' }));
    expect(mail).toHaveTextContent('Not saved yet');
    await fireEvent.click(screen.getByRole('button', { name: 'Change: Email' }));
    fail = false;
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    expect(await screen.findByText('Saved.')).toBeInTheDocument();
    expect(field).toHaveValue('');
    await fireEvent.input(field, { target: { value: '/x' } });
    expect(screen.queryByText('Saved.')).toBeNull();
  });

  it('a channel of a newer daemon can still be switched and tested', async () => {
    setIpc(withSettings([ch({ name: 'pager', target: '' })]));
    await channelsTab();
    expect(screen.getByRole('checkbox', { name: 'Send via pager' })).toBeEnabled();
  });

  it('the result of saving the general settings is at their button', async () => {
    const fake = withSettings([], () => { throw { kind: 'usage', message: 'alarm-after must be at least 1s' }; });
    setIpc(fake);
    render(Notifications, { props: { tab: 'channels' } });
    const general = within(await screen.findByRole('region', { name: 'When something is reported' }));
    await fireEvent.click(screen.getByTestId('general-save'));
    await settle();
    expect(general.getByRole('alert')).toHaveTextContent('alarm-after must be at least 1s');
  });
});

describe('Messages: after the review', () => {
  const HUB_ACK_NOTE = 'alarms of the hub not marked as read: ssh: timeout';
  const mailOnly = (answer: (b: unknown) => unknown) => makeFakeIpc({
    'GET /v1/notify/status': () => status({ channels: [{ name: 'mail', enabled: false, events: ['alarm'], target: '', pending: 0, dropped: 0 }] }),
    'POST /v1/notify/settings': answer,
  });

  it.each(['now', 'earlier'] as const)('%s: claims nothing about a new hub that has not answered, nor shows the old one\'s error', async (tab) => {
    const fake = withAlarms([], { hub_error: 'ssh: old hub timeout' });
    fake.on('GET', '/v1/remote', { target: 'old' });
    fake.on('GET', '/v1/notify/history', []);
    fake.notesFor.set('GET /v1/notify/history', ['alarms of the hub not listed: ssh: old hub timeout']);
    setIpc(fake);
    render(Notifications, { props: { tab } });
    await settle();
    const panel = screen.getByRole('tabpanel');
    expect(screen.getByTestId('hub-missing')).toHaveTextContent('old hub');
    let answer: (v: unknown) => void = () => {};
    fake.on('GET', '/v1/remote', { target: 'new' });
    fake.on('GET', '/v1/notify/status', () => new Promise((r) => (answer = r)));
    fake.notesFor.clear();
    void reloadTopics(['alarms']);
    await settle();
    expect(screen.queryByTestId('hub-missing')).toBeNull();
    expect(panel).toHaveTextContent('Asking the hub…');
    expect(panel).not.toHaveTextContent(/othing to report|No earlier messages/);
    answer(status({ alarms: [] }));
    await settle();
    expect(panel).not.toHaveTextContent('Asking the hub…');
    expect(panel).toHaveTextContent(tab === 'now' ? 'Nothing to report.' : 'No earlier messages.');
  });

  it('this device\'s own alarms stay while a new hub is asked', async () => {
    const fake = withAlarms([alarm()]);
    fake.on('GET', '/v1/remote', { target: 'old' });
    setIpc(fake);
    render(Notifications);
    await settle();
    fake.on('GET', '/v1/remote', { target: 'new' });
    fake.on('GET', '/v1/notify/status', () => new Promise(() => {}));
    void reloadTopics(['alarms']);
    await settle();
    expect(screen.getByText('Something is wrong')).toBeInTheDocument();
    expect(screen.getByRole('tabpanel')).toHaveTextContent('Asking the hub…');
  });

  it('"Acknowledge all" says at the button that the hub was lost just then', async () => {
    const fake = withAlarms([alarm(), alarm({ id: 'h', on_hub: true, title: 'On the hub' })]);
    fake.on('POST', '/v1/notify/ack', { acked: 1 });
    fake.notesFor.set('POST /v1/notify/ack', [HUB_ACK_NOTE]);
    setIpc(fake);
    render(Notifications);
    await fireEvent.click(await screen.findByRole('button', { name: 'Acknowledge all' }));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('The messages of the hub were not acknowledged. ssh: timeout');
    expect(notes.list).toEqual([]);
  });

  it('... but not when the box about the hub says it already', async () => {
    const fake = withAlarms([alarm()], { hub_error: 'ssh: timeout' });
    fake.on('POST', '/v1/notify/ack', { acked: 1 });
    fake.notesFor.set('POST /v1/notify/ack', [HUB_ACK_NOTE]);
    setIpc(fake);
    render(Notifications);
    await fireEvent.click(await screen.findByRole('button', { name: 'Acknowledge all' }));
    await settle();
    expect(screen.getByTestId('hub-missing')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(notes.list).toEqual([]);
  });

  it('keeps what is typed in the general settings while they are saved', async () => {
    let done: (v: unknown) => void = () => {};
    setIpc(mailOnly(() => new Promise((r) => (done = r))));
    render(Notifications, { props: { tab: 'channels' } });
    const disk = await screen.findByLabelText(t('notify.field.disk_min_free_pct'));
    await fireEvent.input(disk, { target: { value: '15' } });
    await fireEvent.click(screen.getByTestId('general-save'));
    await fireEvent.input(disk, { target: { value: '20' } });
    done({ status: status() });
    await settle();
    expect(disk).toHaveValue('20');
  });

  it('refuses a path that is none without repeating it: it may be a secret', async () => {
    const fake = mailOnly(() => ({ status: status() }));
    setIpc(fake);
    await channelsTab();
    const field = screen.getByLabelText(t('notify.field.password_file'));
    await fireEvent.input(field, { target: { value: 'hunter2' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    expect(field).toHaveAccessibleDescription('Enter the full path of a file, starting with "/".');
    expect(fake.count('POST', '/v1/notify/settings')).toBe(0);
    expect(document.body.textContent).not.toContain('hunter2');
    await fireEvent.input(field, { target: { value: ' /home/u/.pw ' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    await settle();
    expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body).toEqual({ channel: 'mail', password_file: '/home/u/.pw' });
  });

  it('takes the error of an acknowledgement back once the message is acknowledged', async () => {
    const fake = withAlarms([alarm()]);
    fake.fail('POST', '/v1/notify/ack', { kind: 'internal', message: 'disk full', code: null });
    setIpc(fake);
    render(Notifications);
    await fireEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
    await screen.findByText('disk full');
    fake.on('GET', '/v1/notify/status', status({ alarms: [alarm({ acked: '2026-10-10T09:00:00Z' })] })); // on another device or the command line
    await reloadTopics(['alarms']);
    await settle();
    expect(screen.getByText('acknowledged')).toBeInTheDocument();
    expect(screen.queryByText('disk full')).toBeNull();
  });

  it('shows the error of the checkbox at the checkbox', async () => {
    setIpc(mailOnly(() => { throw { kind: 'usage', message: 'mail host missing' }; }));
    await channelsTab();
    const box = screen.getByRole('checkbox', { name: 'Send emails' });
    await fireEvent.click(box);
    await settle();
    expect(within(box.closest('div')!).getByRole('alert')).toHaveTextContent('mail host missing');
    expect(screen.getAllByRole('alert')).toHaveLength(1);
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    await settle();
    expect(within(box.closest('div')!).queryByRole('alert')).toBeNull();
    expect(screen.getAllByRole('alert')).toHaveLength(1);
  });

  it('a line that wraps begins with the dot instead of ending in it', async () => {
    setIpc(withAlarms([alarm()]));
    render(Notifications);
    const row = await screen.findByRole('listitem');
    expect([...row.querySelectorAll('.whole')].map((x) => x.textContent)).toEqual(['On this device', `· reported ${formatDate('2026-10-10T08:00:00Z')}`]);
  });
});
