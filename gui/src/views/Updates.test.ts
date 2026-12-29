import { beforeEach, describe, it, expect } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import Updates from './Updates.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { t } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests } from '../lib/stores/topics.svelte';
import { _resetUpdateForTests } from '../lib/stores/update.svelte';

beforeEach(() => {
  _resetTopicsForTests();
  _resetUpdateForTests();
  connection.state = 'up';
  connection.apiLevel = 4;
});

const statusView = { version: 'v0.4.0', api_level: 2, device_id: 'SELF', device_name: 'x', syncthing: { running: true, pid: 1, version: 'v2.1.3', restarts: 0 }, pools: [] };

function setup(routes: Record<string, unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/status': () => statusView,
    'GET /v1/update': () => ({ enabled: true, current: 'v1.0.0', latest: '', available: false }),
    ...routes,
  });
  setIpc(fake);
  return fake;
}
const versions = () => screen.getByTestId('versions');
const terms = () => within(versions()).getAllByRole('term').map((e) => e.textContent);

describe('Updates', () => {
  it('names the versions of window and blackup in plain words', async () => {
    setup();
    render(Updates);
    expect(await within(versions()).findByText('v0.4.0')).toBeInTheDocument();
    expect(within(versions()).getByText('0.4.0-test')).toBeInTheDocument();
    expect(within(versions()).getByText('2')).toBeInTheDocument();
    expect(terms()).toEqual(['Window', 'blackup', 'API level']);
    expect(document.body).not.toHaveTextContent(/daemon/i);
  });

  it('shows a dash when blackup does not answer', async () => {
    setup({ 'GET /v1/status': () => { throw { kind: 'unreachable', message: 'socket not found' }; } });
    render(Updates);
    await waitFor(() => expect(within(versions()).getAllByText('—')).toHaveLength(2));
  });

  it('shows a dash for a window version it could not read, and reads it again', async () => {
    const fake = setup();
    (fake.appInfo as any).mockRejectedValueOnce({ kind: 'internal', message: 'no app info', code: null });
    render(Updates);
    expect(await screen.findByText('no app info')).toBeInTheDocument();
    expect(within(versions()).getByText('—')).toBeInTheDocument();
    await fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await within(versions()).findByText('0.4.0-test')).toBeInTheDocument();
    expect(screen.queryByText('no app info')).toBeNull();
  });

  it('does not judge the API level before it has been read', async () => {
    connection.apiLevel = null;
    setup({ 'GET /v1/update': () => new Promise(() => {}) });
    render(Updates);
    await settle();
    expect(screen.queryByText(t('update.unknown'))).toBeNull();
  });

  it('shows an API level of 1 for a blackup without api_level', async () => {
    const { api_level, ...old } = statusView;
    setup({ 'GET /v1/status': () => old });
    render(Updates);
    expect(await within(versions()).findByText('1')).toBeInTheDocument();
    expect(screen.queryByText('undefined')).toBeNull();
  });

  it('the daily check shows what blackup has when a change fails', async () => {
    setup({ 'POST /v1/update/settings': () => { throw { kind: 'internal', message: 'disk full' }; } });
    render(Updates);
    const daily = (await screen.findByLabelText(t('update.daily'))) as HTMLInputElement;
    await fireEvent.click(daily);
    await screen.findByText('disk full');
    await waitFor(() => expect(daily.checked).toBe(true));
  });

  it('checks for updates and switches the daily check', async () => {
    let view = { enabled: true, current: 'v1.0.0', latest: '', available: false } as Record<string, unknown>;
    const fake = setup({
      'GET /v1/update': () => view,
      'POST /v1/update/check': () => (view = { ...view, latest: 'v2.0.0', available: true, checked_at: '2026-12-28T10:00:00Z' }),
      'POST /v1/update/settings': (b: unknown) => (view = { ...view, enabled: (b as { enabled: boolean }).enabled }),
    });
    render(Updates);
    expect(await screen.findByText(t('update.neverChecked'))).toBeTruthy();
    await fireEvent.click(screen.getByTestId('update-check'));
    expect(await screen.findByTestId('update-available')).toHaveTextContent('Version v2.0.0 is available');
    const daily = screen.getByLabelText(t('update.daily')) as HTMLInputElement;
    expect(daily.checked).toBe(true);
    await fireEvent.click(daily);
    await waitFor(() => expect(view.enabled).toBe(false));
    fake.fail('POST', '/v1/update/check', { kind: 'internal', message: 'offline', code: null });
    await waitFor(() => expect(screen.getByTestId('update-check')).not.toBeDisabled());
    await fireEvent.click(screen.getByTestId('update-check'));
    expect(await screen.findByText(/offline/)).toBeTruthy();
    expect(screen.getByTestId('update-available')).toBeTruthy(); // the last result stays
  });
});
