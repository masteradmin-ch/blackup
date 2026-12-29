import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import HubBackup from '../HubBackup.svelte'; // it loads what this part shows
import { setIpc } from '../../lib/ipc';
import { makeFakeIpc, settle } from '../../test/fakeIpc';
import { t } from '../../lib/i18n/index.svelte';
import { _resetNeedsForTests, knowAlarms, knowHub, needs } from '../../lib/needs.svelte';
import { connection } from '../../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../../lib/stores/topics.svelte';

beforeEach(() => {
  _resetTopicsForTests();
  _resetNeedsForTests();
  connection.state = 'up';
  connection.apiLevel = 2;
});

const remoteOn = { configured: true, target: 'hub.example.org', key_file: '/home/u/.ssh/blackup_restore', public_key: 'ssh-ed25519 AAAA test',
  device: 'SELF', authorized_keys_line: 'command="blackup remote-serve --device SELF",restrict ssh-ed25519 AAAA test' };
const hubAlarm = { id: 'h1', key: 'backup:p9:failing', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z', on_hub: true };
const off = { configured: false, key_file: '/k', device: 'SELF' };

function setup(routes: Record<string, (b: unknown) => unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/remote': () => off,
    'GET /v1/remote/info': () => ({ version: 'v0.7.0', older: false }),
    'GET /v1/backup/status': () => [],
    'GET /v1/backup/hub-settings': () => ({ remote_settings: { allowed: false, limits: {} }, pools: [] }),
    'GET /v1/notify/status': () => ({ channels: [], alarms: [], stale: [], alarm_after_s: 1, disk_min_free_pct: 1, remind_s: 0 }),
    'GET /v1/pools': () => [],
    ...routes,
  });
  setIpc(fake);
  return fake;
}

describe('HubAccess', () => {
  it('its actions are off while blackup is not running or too old', async () => {
    for (const configured of [false, true]) {
      connection.state = 'up';
      connection.apiLevel = 2;
      setup(configured ? { 'GET /v1/remote': () => remoteOn } : {});
      const { unmount } = render(HubBackup);
      if (!configured) await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: 'hub.example.org' } });
      const button = await screen.findByRole('button', { name: configured ? t('device.hubClear') : t('device.hubSet') });
      expect(button).toBeEnabled();
      connection.state = 'down';
      await settle();
      expect(button).toBeDisabled();
      connection.state = 'up';
      connection.apiLevel = 1;
      await settle();
      expect(button).toBeDisabled();
      unmount();
    }
  });

  it('stands last, with its removal at the end', async () => {
    setup({ 'GET /v1/remote': () => remoteOn });
    render(HubBackup);
    await screen.findByText(remoteOn.authorized_keys_line);
    expect(screen.getAllByRole('button').at(-1)).toBe(screen.getByRole('button', { name: t('device.hubClear') }));
  });

  it('shows an error at the button that was pressed', async () => {
    const fail = (message: string) => () => { throw { kind: 'usage', message }; };
    setup({ 'PUT /v1/remote': fail('bad target') });
    const { unmount } = render(HubBackup);
    await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: '-x' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubSet') }));
    expect((await screen.findByText('bad target')).closest('form')).toBeTruthy();
    expect(screen.getByLabelText(t('device.hubTarget'))).toHaveValue('-x');
    unmount();
    setup({ 'GET /v1/remote': () => remoteOn, 'DELETE /v1/remote': fail('not now') });
    render(HubBackup);
    await fireEvent.click(await screen.findByRole('button', { name: t('device.hubClear') }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    expect((await screen.findByText('not now')).closest('.panel > *')).toContainElement(screen.getByRole('button', { name: t('device.hubClear') }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('sets up hub access', async () => {
    let on = false;
    const fake = setup({ 'GET /v1/remote': () => (on ? remoteOn : off), 'PUT /v1/remote': () => { on = true; return remoteOn; } });
    render(HubBackup);
    await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: 'hub.example.org' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubSet') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'PUT' && c.path === '/v1/remote')?.body).toEqual({ target: 'hub.example.org' }));
    expect(await screen.findByText(remoteOn.authorized_keys_line)).toBeTruthy();
  });

  it('another hub, or none, takes the alarms of the old one away', async () => {
    const known = () => {
      knowHub('old');
      knowAlarms({ alarms: [{ id: 'h1', key: 'k', severity: 'alarm', title: 'x', text: '', raised: '2026-10-14T21:02:00Z', on_hub: true }], asked: 'old' } as never);
      expect(needs.items).toHaveLength(1);
    };
    known();
    let on = false;
    setup({ 'GET /v1/remote': () => (on ? remoteOn : off), 'PUT /v1/remote': () => { on = true; return remoteOn; } });
    const { unmount } = render(HubBackup);
    await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: 'hub.example.org' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubSet') }));
    await screen.findByText(remoteOn.authorized_keys_line);
    expect(needs.items).toEqual([]);
    unmount();
    known();
    setup({ 'GET /v1/remote': () => remoteOn, 'DELETE /v1/remote': () => ({}) });
    render(HubBackup);
    await fireEvent.click(await screen.findByRole('button', { name: t('device.hubClear') }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await waitFor(() => expect(needs.items).toEqual([]));
  });

  it('copies the authorized_keys line and asks before removing hub access', async () => {
    const fake = setup({ 'GET /v1/remote': () => remoteOn, 'DELETE /v1/remote': () => ({}) });
    render(HubBackup);
    await fireEvent.click(await screen.findByRole('button', { name: 'Show the key for the hub' }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.copyLine') }));
    expect(fake.writeClipboard).toHaveBeenCalledWith(remoteOn.authorized_keys_line);
    expect(await screen.findByText(t('hub.copied'))).toBeTruthy();
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClear') }));
    expect(fake.calls.some((c) => c.method === 'DELETE')).toBe(false);
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await waitFor(() => expect(fake.calls.some((c) => c.method === 'DELETE' && c.path === '/v1/remote')).toBe(true));
  });

  it('shows no hub setup form while the hub state is still loading', async () => {
    let release!: (v: unknown) => void;
    setup({ 'GET /v1/remote': () => new Promise((r) => (release = r)) });
    render(HubBackup);
    await settle();
    expect(screen.queryByLabelText(t('device.hubTarget'))).toBeNull();
    release({ configured: false, key_file: '/k', device: 'SELF' });
    expect(await screen.findByLabelText(t('device.hubTarget'))).toBeTruthy();
  });

  it('offers hub setup when the hub state could not be loaded', async () => {
    setup({ 'GET /v1/remote': () => { throw { kind: 'unreachable', message: 'remote down' }; } });
    render(HubBackup);
    expect(await screen.findByText('remote down')).toBeTruthy();
    expect(screen.getByLabelText(t('device.hubTarget'))).toBeTruthy();
  });

  it('shows hub access as removed even when the follow-up load fails', async () => {
    let removed = false;
    setup({
      'GET /v1/remote': () => { if (!removed) return remoteOn; throw { kind: 'unreachable', message: 'remote down' }; },
      'DELETE /v1/remote': () => { removed = true; return {}; },
      'GET /v1/notify/status': () => { if (removed) throw { kind: 'internal', message: 'x' }; return { channels: [], alarms: [hubAlarm], stale: [], alarm_after_s: 1, disk_min_free_pct: 1, remind_s: 0 }; },
    });
    render(HubBackup);
    await screen.findByText(remoteOn.authorized_keys_line);
    await waitFor(() => expect(needs.items).toHaveLength(1));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClear') }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await waitFor(() => expect(screen.queryByText(remoteOn.authorized_keys_line)).toBeNull());
    expect(screen.getByLabelText(t('device.hubTarget'))).toBeTruthy();
    expect(needs.items).toEqual([]); // its alarms go with it
  });

  it('a removed hub is not asked again, also when blackup comes back', async () => {
    let on = true;
    const fake = setup({ 'GET /v1/remote': () => (on ? remoteOn : off), 'DELETE /v1/remote': () => { on = false; return {}; } });
    render(HubBackup);
    await fireEvent.click(await screen.findByRole('button', { name: t('device.hubClear') }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await screen.findByLabelText(t('device.hubTarget'));
    await settle();
    const before = fake.count('GET', '/v1/backup/hub-settings');
    connection.state = 'down';
    await settle();
    connection.state = 'up';
    await settle();
    expect(fake.count('GET', '/v1/backup/hub-settings')).toBe(before);
  });

  it('a request from before does not bring the old hub back', async () => {
    const late: (() => void)[] = []; // answers held back
    let hold = false;
    let now: object = remoteOn;
    const fake = setup({
      'GET /v1/remote': () => (hold ? new Promise((res) => late.push(() => res(remoteOn))) : now),
      'DELETE /v1/remote': () => { hold = false; now = off; return {}; },
    });
    render(HubBackup);
    await screen.findByText(remoteOn.authorized_keys_line);
    await settle();
    hold = true;
    void reloadTopics(['alarms']);
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClear') }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await screen.findByLabelText(t('device.hubTarget'));
    expect(late.length).toBeGreaterThan(1);
    await settle();
    const before = fake.count('GET', '/v1/backup/hub-settings');
    for (const answer of late) answer();
    await settle();
    expect(fake.count('GET', '/v1/backup/hub-settings')).toBe(before); // not even for a moment
    expect(screen.getByLabelText(t('device.hubTarget'))).toBeTruthy();
  });

  it('copies the key, and says at the button when that does not work', async () => {
    const fake = setup({ 'GET /v1/remote': () => remoteOn });
    render(HubBackup);
    await fireEvent.click(await screen.findByRole('button', { name: 'Show the key for the hub' }));
    const button = screen.getByRole('button', { name: 'Copy key' });
    await fireEvent.click(button);
    expect(fake.writeClipboard).toHaveBeenCalledWith(remoteOn.public_key);
    const part = button.closest('.part')!;
    await waitFor(() => expect(part).toHaveTextContent('Copied.'));
    fake.writeClipboard.mockRejectedValue({ kind: 'internal', message: 'no clipboard', code: null });
    await fireEvent.click(button);
    await waitFor(() => expect(part).toHaveTextContent('no clipboard'));
    expect(part).not.toHaveTextContent('Copied.');
  });

  it('the focus goes to the section after setting up, and to the field after removing', async () => {
    let on = false;
    setup({ 'GET /v1/remote': () => (on ? remoteOn : off), 'PUT /v1/remote': () => { on = true; return remoteOn; }, 'DELETE /v1/remote': () => { on = false; return {}; } });
    render(HubBackup);
    await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: 'hub.example.org' } });
    const button = screen.getByRole('button', { name: t('device.hubSet') });
    button.focus();
    await fireEvent.click(button);
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Access to the hub' })).toHaveFocus());
    const clear = screen.getByRole('button', { name: t('device.hubClear') });
    clear.focus(); // a click does it in the browser
    await fireEvent.click(clear);
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await waitFor(() => expect(screen.getByLabelText(t('device.hubTarget'))).toHaveFocus());
  });

  describe('the key for the hub', () => {
    const toggle = () => screen.getByRole('button', { name: /^(Show|Hide) the key for the hub$/ });
    const isOpen = () => toggle().getAttribute('aria-expanded') === 'true';
    const refuse = (e: object) => () => { throw e; };
    const denied = { kind: 'conflict', code: 'hub_unreachable', message: 'hub not reachable: user@hub: Permission denied (publickey).' };
    const down = { kind: 'conflict', code: 'hub_unreachable', message: 'hub not reachable: timed out' };
    const status = (hub_error?: string) => () => ({ channels: [], alarms: [], stale: [], alarm_after_s: 1, disk_min_free_pct: 1, remind_s: 0, hub_error });
    const fine = { remote_settings: { allowed: false, limits: {} }, pools: [] };
    /** The page with a hub whose answer can be changed; ask() asks it again. */
    async function show(first: () => unknown) {
      let answer = first;
      let works = false;
      setup({ 'GET /v1/remote': () => remoteOn, 'GET /v1/backup/hub-settings': () => answer(), 'GET /v1/notify/status': () => status(works ? undefined : 'x')() });
      render(HubBackup);
      await screen.findByText(remoteOn.authorized_keys_line);
      await settle();
      return async (next: () => unknown, ok = false) => {
        answer = next;
        works = ok;
        connection.state = 'down';
        await settle();
        connection.state = 'up';
        await settle();
      };
    }

    it('is folded once the hub has answered', async () => {
      await show(() => fine);
      expect(isOpen()).toBe(false);
      expect(screen.queryByRole('button', { name: 'Copy line' })).toBeNull();
      expect(document.getElementById(toggle().getAttribute('aria-controls')!)).toContainElement(screen.getByText(remoteOn.public_key));
      await fireEvent.click(toggle());
      expect(isOpen()).toBe(true);
      expect(screen.getByRole('button', { name: 'Copy line' })).toBeVisible();
    });

    it.each([
      ['has not answered yet', () => new Promise(() => {})],
      ['cannot be reached', refuse(down)],
      ['refuses the key', refuse(denied)],
      ['refuses the device', refuse({ kind: 'usage', message: 'hub: not a member' })],
    ])('is open, with what to do, while the hub %s', async (_, answer) => {
      await show(answer);
      expect(isOpen()).toBe(true);
      expect(screen.getByText(t('hub.keyNext'))).toBeVisible();
    });

    it('an older hub without the question has answered too', async () => {
      await show(refuse({ kind: 'conflict', code: 'hub_unsupported', message: 'x' }));
      expect(isOpen()).toBe(false);
    });

    it('folds with the first answer, stays so when the hub is away, opens when it refuses', async () => {
      const ask = await show(refuse(denied));
      await ask(() => fine, true);
      expect(isOpen()).toBe(false);
      await ask(refuse(down));
      expect(isOpen()).toBe(false);
      await ask(refuse(denied));
      expect(isOpen()).toBe(true);
    });

    it('what the user chose stays, whatever the hub answers', async () => {
      const ask = await show(() => fine);
      await fireEvent.click(toggle());
      await ask(() => fine, true);
      expect(isOpen()).toBe(true);
      await fireEvent.click(toggle());
      await ask(refuse(denied));
      expect(isOpen()).toBe(false);
    });

    it('does not fold while it is being copied', async () => {
      const ask = await show(refuse(denied));
      await fireEvent.click(screen.getByRole('button', { name: 'Copy line' }));
      await ask(() => fine, true);
      expect(isOpen()).toBe(true);
    });
  });

  describe('hub version', () => {
    const show = async (answer: () => unknown, level = 4) => {
      const calls = { n: 0 };
      setup({ 'GET /v1/remote': () => remoteOn, 'GET /v1/remote/info': () => { calls.n++; return answer(); } });
      connection.apiLevel = level;
      render(HubBackup);
      await screen.findByText(remoteOn.authorized_keys_line);
      await settle();
      return calls;
    };

    it('shows it, and how to update an older hub', async () => {
      await show(() => ({ version: 'v0.6.0', older: true }));
      expect((await screen.findByTestId('hub-version')).textContent).toContain('v0.6.0');
      expect(screen.getByTestId('hub-older').textContent).toContain('scripts/hub/setup.sh');
    });

    it('gives no hint when the hub is up to date', async () => {
      await show(() => ({ version: 'v0.7.0', older: false }));
      expect((await screen.findByTestId('hub-version')).textContent).toContain('v0.7.0');
      expect(screen.queryByTestId('hub-older')).toBeNull();
    });

    it('calls a hub that does not know the question older than 0.6', async () => {
      await show(() => { throw { kind: 'conflict', code: 'hub_unsupported', message: 'x' }; });
      await waitFor(() => expect(screen.getByTestId('hub-version').textContent).toContain(t('device.hubVersionOld')));
      expect(screen.getByTestId('hub-older')).toBeTruthy();
    });

    it('keeps the page usable when the hub is not reachable', async () => {
      await show(() => { throw { kind: 'conflict', code: 'hub_unreachable', message: 'x' }; });
      await waitFor(() => expect(screen.getByTestId('hub-version').textContent).toContain(t('device.hubVersionUnreachable')));
      expect(screen.queryByTestId('hub-older')).toBeNull();
      expect(screen.getByRole('button', { name: t('device.hubClear') })).toBeTruthy();
    });

    it('is only the last known one while blackup is not running', async () => {
      await show(() => ({ version: 'v0.6.0', older: true }));
      await screen.findByTestId('hub-older');
      connection.state = 'down';
      await settle();
      expect(screen.getByTestId('hub-version')).toHaveTextContent('Last known: The hub runs blackup v0.6.0.');
      expect(screen.queryByTestId('hub-older')).toBeNull();
    });

    it('does not ask an older daemon', async () => {
      const calls = await show(() => ({ version: 'v0.6.0', older: false }), 3);
      expect(calls.n).toBe(0);
      expect(screen.queryByTestId('hub-version')).toBeNull();
    });
  });
});
