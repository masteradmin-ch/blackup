import { describe, it, expect, beforeEach } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/svelte';
import Device from './Device.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests } from '../lib/stores/topics.svelte';

beforeEach(() => {
  _resetTopicsForTests();
  connection.state = 'up';
  connection.apiLevel = 2;
});

const statusView = { version: 'v0.4.0', api_level: 2, device_id: 'SELF', device_name: 'desktop', syncthing: { running: true, pid: 1, version: 'v2.1.3', restarts: 0 }, pools: [] };

function setup(routes: Record<string, (b: unknown) => unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/status': () => statusView,
    'GET /v1/device/addresses': () => ({ addresses: ['tcp://203.0.113.5:22000'], pools: [{ pool: 'projects', announced: true }] }),
    ...routes,
  });
  setIpc(fake);
  return fake;
}

describe('Device', () => {
  // Final review I2 (spec §6)
  it('disables every action while the daemon is down or too old', async () => {
    setup();
    render(Device);
    const name = (await screen.findByLabelText(t('device.name'))) as HTMLInputElement;
    await waitFor(() => expect(name.value).toBe('desktop'));
    const disabled = () => [t('device.saveName'), t('device.saveAddresses')].map((n) => (screen.getByRole('button', { name: n }) as HTMLButtonElement).disabled);
    await waitFor(() => expect(disabled()).toEqual([false, false]));
    connection.state = 'down';
    await settle();
    expect(disabled()).toEqual([true, true]);
    connection.state = 'up';
    connection.apiLevel = 1;
    await settle();
    expect(disabled()).toEqual([true, true]);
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
    const name = await screen.findByDisplayValue('desktop');
    await fireEvent.input(name, { target: { value: 'study' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveName') }));
    expect(await screen.findByText('control folder of projects not synced yet')).toBeTruthy();
    expect(name).toHaveAccessibleDescription('control folder of projects not synced yet');
    expect(name).toHaveValue('study');
  });

  it('refused while paused: "Resume" at the field, and then the same text can be saved', async () => {
    const refuse = () => { throw { kind: 'conflict', message: 'syncing is paused on this device; resume it first', code: 'paused' }; };
    const fake = setup({ 'PUT /v1/device/name': refuse, 'PUT /v1/device/addresses': refuse, 'POST /v1/resume': () => ({ paused: false }) });
    render(Device);
    const name = await screen.findByDisplayValue('desktop');
    const area = screen.getByLabelText(t('device.addresses'));
    await fireEvent.input(name, { target: { value: 'study' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveName') }));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Syncing is paused.');
    expect(screen.getByRole('alert')).not.toHaveTextContent('resume it first');
    await fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Please try again.');
    expect(name).toHaveValue('study');
    fake.on('PUT', '/v1/device/name', {});
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveName') }));
    await settle();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByText(t('device.renamed'))).toBeInTheDocument();

    await fireEvent.input(area, { target: { value: 'tcp://203.0.113.9:22000' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveAddresses') }));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Syncing is paused.');
    expect(screen.getByRole('button', { name: 'Resume' })).toBeInTheDocument();
    expect(area).toHaveValue('tcp://203.0.113.9:22000');
  });

  it('shows a failed save of the addresses at their field and keeps the text', async () => {
    setup({ 'PUT /v1/device/addresses': () => { throw { kind: 'usage', message: 'not an address: x' }; } });
    render(Device);
    const area = await screen.findByLabelText(t('device.addresses'));
    await waitFor(() => expect(area).toHaveValue('tcp://203.0.113.5:22000'));
    await fireEvent.input(area, { target: { value: 'x' } });
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveAddresses') }));
    await waitFor(() => expect(area).toHaveAccessibleDescription('not an address: x'));
    expect(area).toHaveValue('x');
  });

  it('a failure at one field stays when the other one is saved', async () => {
    setup({ 'PUT /v1/device/name': () => { throw { kind: 'conflict', message: 'not synced yet' }; }, 'PUT /v1/device/addresses': (b) => ({ ...(b as object), pools: [] }) });
    render(Device);
    const name = await screen.findByDisplayValue('desktop');
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveName') }));
    await waitFor(() => expect(name).toHaveAccessibleDescription('not synced yet'));
    await fireEvent.click(screen.getByRole('button', { name: t('device.saveAddresses') }));
    expect(await screen.findByText(t('device.addressesSaved'))).toBeInTheDocument();
    expect(name).toHaveAccessibleDescription('not synced yet');
  });

  it('a current name is not called old because the addresses could not be loaded', async () => {
    setup({ 'GET /v1/device/addresses': () => { throw { kind: 'internal', message: 'boom' }; } });
    render(Device);
    await screen.findByDisplayValue('desktop');
    await screen.findByText('boom');
    expect(screen.queryByText('Last known.')).toBeNull();
  });

  it('shows the device ID', async () => {
    setup();
    render(Device);
    expect(await screen.findByText('SELF')).toBeInTheDocument();
    expect(screen.getByText('Device ID')).toBeInTheDocument();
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

  describe('where the fixed addresses are announced', () => {
    const addr = 'tcp://203.0.113.5:22000';
    const said = () => screen.queryAllByRole('listitem').map((li) => li.textContent);
    const both = (announced: boolean) => ['projects', 'photos'].map((pool) => ({ pool, announced }));

    it.each([
      ['none, and none announced', [], both(true), []], // "announced" says that the pool has the same as this device
      ['one', [addr], both(true), ['announced in projects', 'announced in photos']],
      ['one that no pool has yet', [addr], both(false), ['not yet announced in projects', 'not yet announced in photos']],
      // a pool still has an old address, or its log cannot be read: the answer is the same for both
      ['none, and a pool that has not the same', [], [{ pool: 'projects', announced: false }], []],
    ])('%s', async (_, addresses, pools, want) => {
      setup({ 'GET /v1/device/addresses': () => ({ addresses, pools }) });
      render(Device);
      await screen.findByDisplayValue('desktop');
      await settle();
      expect(said()).toEqual(want);
    });

    it('comes with the first address that is saved, not while it is typed', async () => {
      let answer = { addresses: [] as string[], pools: both(true) };
      setup({ 'GET /v1/device/addresses': () => answer, 'PUT /v1/device/addresses': (b) => (answer = { ...(b as { addresses: string[] }), pools: both(false) }) });
      render(Device);
      await screen.findByDisplayValue('desktop');
      await fireEvent.input(screen.getByLabelText(t('device.addresses')), { target: { value: addr } });
      expect(said()).toEqual([]);
      await fireEvent.click(screen.getByRole('button', { name: t('device.saveAddresses') }));
      await settle();
      expect(said()).toHaveLength(2);
    });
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
});
