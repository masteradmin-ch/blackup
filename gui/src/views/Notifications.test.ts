import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import Notifications from './Notifications.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { formatDate, t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';
import { initDesktop } from '../lib/desktop.svelte';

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

async function channelsTab() {
  await fireEvent.click(await screen.findByRole('tab', { name: t('notify.tab.channels') }));
}

beforeEach(() => {
  _resetTopicsForTests();
  connection.state = 'up';
  connection.apiLevel = 2;
});

describe('Notifications', () => {
  // Final review I2 (spec §6): alarms, general settings and channel forms
  it('disables every action while the daemon is down or too old', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    render(Notifications);
    await screen.findByText('Backup of projects failing');
    const alarmButtons = () => [t('notify.ackAll'), t('notify.ack')].map((n) => (screen.getByRole('button', { name: n }) as HTMLButtonElement).disabled);
    expect(alarmButtons()).toEqual([false, false]);
    connection.state = 'down';
    await settle();
    expect(alarmButtons()).toEqual([true, true]);
    await channelsTab();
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

  it('lists active alarms newest first and marks hub alarms', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    render(Notifications);
    expect(await screen.findByText('Backup of projects failing')).toBeTruthy();
    expect(screen.getByText(t('backup.onHubTag'))).toBeTruthy();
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

  it('shows config and hub errors', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status({ config_error: 'notify.json is invalid', hub_error: 'ssh: timeout' }) }));
    render(Notifications);
    expect(await screen.findByText('notify.json is invalid')).toBeTruthy();
    expect(screen.getByText(t('notify.hubError', { error: 'ssh: timeout' }))).toBeTruthy();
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
    render(Notifications);
    await channelsTab();
    await fireEvent.click(await screen.findByLabelText(t('notify.channel.enabled', { channel: 'mail' })));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body).toEqual({ channel: 'mail', enabled: true }));
  });

  it('puts the checkbox back when enabling fails', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status(),
      'POST /v1/notify/settings': () => { throw { kind: 'usage', message: 'mail host missing' }; } }));
    render(Notifications);
    await channelsTab();
    const box = (await screen.findByLabelText(t('notify.channel.enabled', { channel: 'mail' }))) as HTMLInputElement;
    await fireEvent.click(box);
    expect(await screen.findByText('mail host missing')).toBeTruthy();
    expect(box.checked).toBe(false);
  });

  it('shows a generated ntfy topic once and copies it', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ topic: 'blackup-x7f3', status: status() }) });
    setIpc(fake);
    render(Notifications);
    await channelsTab();
    await fireEvent.click(await screen.findByRole('button', { name: t('notify.generateTopic') }));
    expect(await screen.findByText('blackup-x7f3')).toBeTruthy();
    expect(fake.calls.find((c) => c.path === '/v1/notify/settings')?.body).toEqual({ channel: 'ntfy', generate_topic: true });
    await fireEvent.click(screen.getByRole('button', { name: t('notify.copy') }));
    expect(fake.writeClipboard).toHaveBeenCalledWith('blackup-x7f3');
  });

  it('sends only the filled fields of a mail channel; tls only when chosen', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    render(Notifications);
    await channelsTab();
    const mail = (await screen.findByRole('heading', { name: 'mail' })).closest('section')!;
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
    render(Notifications);
    await channelsTab();
    const mail = (await screen.findByRole('heading', { name: 'mail' })).closest('section')!;
    await fireEvent.change(mail.querySelector('select') as HTMLSelectElement, { target: { value: 'tls' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    await waitFor(() => expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(true));
    expect((fake.calls.find((c) => c.path === '/v1/notify/settings')!.body as Record<string, unknown>).tls).toBe('tls');
  });

  it('rejects a bad port instead of sending 0', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    render(Notifications);
    await channelsTab();
    const mail = (await screen.findByRole('heading', { name: 'mail' })).closest('section')!;
    await fireEvent.input(mail.querySelector('[id="mail-port"]') as HTMLInputElement, { target: { value: 'abc' } });
    await fireEvent.click(screen.getByTestId('channel-save-mail'));
    expect(await screen.findByText(t('form.wholeNumber'))).toBeTruthy();
    expect(fake.calls.some((c) => c.path === '/v1/notify/settings')).toBe(false);
  });

  it('keeps typed channel fields when the status reloads', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    render(Notifications);
    await channelsTab();
    const field = (await screen.findByLabelText(t('notify.field.host'))) as HTMLInputElement;
    await fireEvent.input(field, { target: { value: 'smtp.example.org' } });
    await reloadTopics(['alarms']);
    await settle();
    expect((screen.getByLabelText(t('notify.field.host')) as HTMLInputElement).value).toBe('smtp.example.org');
  });

  it('never has a password or token input', async () => {
    setIpc(makeFakeIpc({ 'GET /v1/notify/status': () => status() }));
    const { container } = render(Notifications);
    await channelsTab();
    await screen.findByLabelText(t('notify.field.host'));
    expect(container.querySelector('input[type="password"]')).toBeNull();
  });

  it('saves the general settings; an empty number is refused', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    render(Notifications);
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
    render(Notifications);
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
    render(Notifications);
    expect(await screen.findByText(t('notify.noAlarms'))).toBeTruthy();
    await fireEvent.click(screen.getByRole('tab', { name: t('notify.tab.history') }));
    expect(await screen.findByText('Old problem')).toBeTruthy();
  });

  it('sends events only when the user changed them', async () => {
    const fake = makeFakeIpc({ 'GET /v1/notify/status': () => status(), 'POST /v1/notify/settings': () => ({ status: status() }) });
    setIpc(fake);
    render(Notifications);
    await channelsTab();
    const ntfy = (await screen.findByRole('heading', { name: 'ntfy' })).closest('section')!;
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
    render(Notifications);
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
    render(Notifications);
    await channelsTab();
    const ntfy = (await screen.findByRole('heading', { name: 'ntfy' })).closest('section')!;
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
    render(Notifications);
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
    render(Notifications);
    await channelsTab();
    await fireEvent.input(await screen.findByLabelText(t('notify.field.disk_min_free_pct')), { target: { value: '25' } });
    remind = 3600;
    await reloadTopics(['alarms']);
    await waitFor(() => expect((screen.getByLabelText(t('notify.field.remind_s')) as HTMLInputElement).value).toBe('1h'));
    expect((screen.getByLabelText(t('notify.field.disk_min_free_pct')) as HTMLInputElement).value).toBe('25');
  });
});
