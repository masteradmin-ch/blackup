import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import Device from './Device.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';

beforeEach(() => {
  connection.state = 'up';
  connection.apiLevel = 2;
});

const statusView = { version: 'v0.4.0', api_level: 2, device_id: 'SELF', device_name: 'desktop', syncthing: { running: true, pid: 1, version: 'v2.1.3', restarts: 0 }, pools: [] };
const remoteOn = { configured: true, target: 'docker', key_file: '/home/u/.ssh/blackup_restore', public_key: 'ssh-ed25519 AAAA test',
  device: 'SELF', authorized_keys_line: 'command="blackup remote-serve --device SELF",restrict ssh-ed25519 AAAA test' };

function setup(routes: Record<string, (b: unknown) => unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/status': () => statusView,
    'GET /v1/device/addresses': () => ({ addresses: ['tcp://203.0.113.5:22000'], pools: [{ pool: 'projects', announced: true }] }),
    'GET /v1/remote': () => ({ configured: false, key_file: '/k', device: 'SELF' }),
    ...routes,
  });
  setIpc(fake);
  return fake;
}

describe('Device', () => {
  // Final review I2 (spec §6)
  it('disables every action while the daemon is down or too old', async () => {
    for (const configured of [false, true]) {
      connection.state = 'up';
      connection.apiLevel = 2;
      setup(configured ? { 'GET /v1/remote': () => remoteOn } : {});
      const { unmount } = render(Device);
      const name = (await screen.findByLabelText(t('device.name'))) as HTMLInputElement;
      await waitFor(() => expect(name.value).toBe('desktop'));
      if (configured) await screen.findByRole('button', { name: t('device.hubClear') });
      else await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: 'docker' } });
      const names = [t('device.saveName'), t('device.saveAddresses'), configured ? t('device.hubClear') : t('device.hubSet')];
      const disabled = () => names.map((n) => (screen.getByRole('button', { name: n }) as HTMLButtonElement).disabled);
      await waitFor(() => expect(disabled()).toEqual([false, false, false]));
      connection.state = 'down';
      await settle();
      expect(disabled()).toEqual([true, true, true]);
      connection.state = 'up';
      connection.apiLevel = 1;
      await settle();
      expect(disabled()).toEqual([true, true, true]);
      unmount();
    }
  });

  it('renames the device', async () => {
    const fake = setup({ 'PUT /v1/device/name': () => ({}) });
    render(Device);
    const name = (await screen.findByLabelText(t('device.name'))) as HTMLInputElement;
    await waitFor(() => expect(name.value).toBe('desktop'));
    await fireEvent.input(name, { target: { value: 'fedora-desk' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveName') }));
    await waitFor(() => expect(fake.calls.find((c) => c.path === '/v1/device/name')?.body).toEqual({ name: 'fedora-desk' }));
  });

  it('shows a conflict when renaming is not possible yet', async () => {
    setup({ 'PUT /v1/device/name': () => { throw { kind: 'conflict', message: 'control folder of projects not synced yet' }; } });
    render(Device);
    await screen.findByDisplayValue('desktop');
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveName') }));
    expect(await screen.findByText('control folder of projects not synced yet')).toBeTruthy();
  });

  it('saves fixed addresses one per line', async () => {
    const fake = setup({ 'PUT /v1/device/addresses': (b) => ({ ...(b as object), pools: [] }) });
    render(Device);
    const area = (await screen.findByLabelText(t('device.addresses'))) as HTMLTextAreaElement;
    await waitFor(() => expect(area.value).toBe('tcp://203.0.113.5:22000'));
    await fireEvent.input(area, { target: { value: 'tcp://203.0.113.5:22000\n\n quic://203.0.113.5:22000 ' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveAddresses') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'PUT' && c.path === '/v1/device/addresses')?.body)
      .toEqual({ addresses: ['tcp://203.0.113.5:22000', 'quic://203.0.113.5:22000'] }));
  });

  it('sets up hub access', async () => {
    const fake = setup({ 'PUT /v1/remote': () => remoteOn });
    render(Device);
    await fireEvent.input(await screen.findByLabelText(t('device.hubTarget')), { target: { value: 'docker' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubSet') }));
    await waitFor(() => expect(fake.calls.find((c) => c.method === 'PUT' && c.path === '/v1/remote')?.body).toEqual({ target: 'docker' }));
    expect(await screen.findByText(remoteOn.authorized_keys_line)).toBeTruthy();
  });

  it('copies the authorized_keys line and asks before removing hub access', async () => {
    const fake = setup({ 'GET /v1/remote': () => remoteOn, 'DELETE /v1/remote': () => ({}) });
    render(Device);
    await screen.findByText(remoteOn.authorized_keys_line);
    await fireEvent.click(screen.getByRole('button', { name: t('device.copyLine') }));
    expect(fake.writeClipboard).toHaveBeenCalledWith(remoteOn.authorized_keys_line);
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClear') }));
    expect(fake.calls.some((c) => c.method === 'DELETE')).toBe(false);
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await waitFor(() => expect(fake.calls.some((c) => c.method === 'DELETE' && c.path === '/v1/remote')).toBe(true));
  });

  it('does not send a second rename while one is running', async () => {
    let n = 0;
    let release: (v: unknown) => void = () => {};
    const fake = setup({ 'PUT /v1/device/name': () => { n++; return new Promise((r) => (release = r)); } });
    render(Device);
    await screen.findByDisplayValue('desktop');
    const btn = screen.getByRole('button', { name: t('device.saveName') });
    await fireEvent.click(btn);
    await fireEvent.click(btn);
    expect(n).toBe(1);
    release({});
    await waitFor(() => expect((btn as HTMLButtonElement).disabled).toBe(false));
    expect(fake.calls.filter((c) => c.path === '/v1/device/name')).toHaveLength(1);
  });

  it('keeps the forms and shows the error when a section fails to load', async () => {
    setup({ 'GET /v1/device/addresses': () => { throw { kind: 'unreachable', message: 'socket gone' }; } });
    render(Device);
    expect(await screen.findByText('socket gone')).toBeTruthy();
    expect(screen.getByLabelText(t('device.addresses'))).toBeTruthy();
    expect((screen.getByRole('button', { name: t('device.saveAddresses') }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('shows no hub setup form while the hub state is still loading', async () => {
    let release!: (v: unknown) => void;
    setup({ 'GET /v1/remote': () => new Promise((r) => (release = r)) });
    render(Device);
    await settle();
    expect(screen.queryByLabelText(t('device.hubTarget'))).toBeNull();
    release({ configured: false, key_file: '/k', device: 'SELF' });
    expect(await screen.findByLabelText(t('device.hubTarget'))).toBeTruthy();
  });

  it('offers hub setup when the hub state could not be loaded', async () => {
    setup({ 'GET /v1/remote': () => { throw { kind: 'unreachable', message: 'remote down' }; } });
    render(Device);
    expect(await screen.findByText('remote down')).toBeTruthy();
    expect(screen.getByLabelText(t('device.hubTarget'))).toBeTruthy();
  });

  it('shows hub access as removed even when the follow-up load fails', async () => {
    let gets = 0;
    setup({
      'GET /v1/remote': () => { if (gets++ === 0) return remoteOn; throw { kind: 'unreachable', message: 'remote down' }; },
      'DELETE /v1/remote': () => ({}),
    });
    render(Device);
    await screen.findByText(remoteOn.authorized_keys_line);
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClear') }));
    await fireEvent.click(screen.getByRole('button', { name: t('device.hubClearConfirm') }));
    await waitFor(() => expect(screen.queryByText(remoteOn.authorized_keys_line)).toBeNull());
    expect(screen.getByLabelText(t('device.hubTarget'))).toBeTruthy();
  });

  describe('hub version', () => {
    const show = async (answer: () => unknown, level = 4) => {
      const calls = { n: 0 };
      setup({ 'GET /v1/remote': () => remoteOn, 'GET /v1/remote/info': () => { calls.n++; return answer(); } });
      connection.apiLevel = level;
      render(Device);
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

    it('does not ask an older daemon', async () => {
      const calls = await show(() => ({ version: 'v0.6.0', older: false }), 3);
      expect(calls.n).toBe(0);
      expect(screen.queryByTestId('hub-version')).toBeNull();
    });
  });
});
