import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/svelte';
import { REFRESH_MS } from '../../../lib/explorer.svelte';
import { connection } from '../../../lib/stores/connection.svelte';
import { entry, ExplorerApi, state } from '../../../test/explorerApi';
import Versions from '../../Versions.svelte';

const at = (d: number, h: number, m: number) => new Date(2026, 11, d, h, m).toISOString();
let api: ExplorerApi;
const later = (ms = 0) => vi.advanceTimersByTimeAsync(ms);

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(2026, 11, 29, 14, 10) });
  connection.state = 'up';
  connection.apiLevel = 6;
  api = new ExplorerApi();
  api.states = [state(at(28, 18, 45)), state(at(24, 17, 20))];
  api.rows = { '': [entry('budget.ods')], Bills: [] };
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});
async function show(path = '') {
  render(Versions, { props: { id: 'p1', path } });
  await later();
}
const notice = () => screen.queryByTestId('explorer-list-notice');
const region = () => screen.getByTestId('explorer-list-status');
const calendar = () => screen.getByTestId('explorer-state');
const without = (over = {}) => {
  api.states = [];
  api.list = { origin: 'none', reachable: true, incomplete: false, ...over };
};

describe('the notice about the list', () => {
  it('is not there when nothing is missing', async () => {
    await show();
    expect(notice()).toBeNull();
    expect(region()).toBeEmptyDOMElement();
    expect(calendar()).not.toHaveAttribute('aria-describedby');
  });

  it('without the hub it is calm, says from when the list is, and everything goes on', async () => {
    api.list = { ...api.list, reachable: false, problem: 'unreachable', as_of: at(28, 18, 45) };
    await show();
    expect(notice()).toHaveTextContent('The hub cannot be reached');
    expect(notice()).toHaveTextContent(/The list is from yesterday, 6:45\sPM\./);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(within(notice()!).queryByRole('link')).toBeNull();
    expect(calendar()).toHaveAttribute('aria-disabled', 'false');
    await fireEvent.click(screen.getByTestId('explorer-older'));
    await later();
    expect(screen.getByTestId('explorer-past')).toBeInTheDocument();
    expect(notice()).toBeInTheDocument();
  });

  it.each(['no-hub', 'hub-old'])('%s leads to the page of the hub, and says why the calendar is off', async (problem) => {
    without({ problem, reachable: problem === 'hub-old' });
    await show();
    expect(within(notice()!).getByRole('link', { name: 'Hub & backup' })).toHaveAttribute('href', '#/backup');
    expect(calendar()).toHaveAttribute('aria-disabled', 'true');
    expect(calendar()).toHaveAccessibleDescription(region().textContent!.replace(/\s+/g, ' ').trim());
  });

  it('nothing yet: says why, and what brings states', async () => {
    without();
    await show();
    expect(notice()).toHaveTextContent('The hub has no backup of this pool yet. Each backup adds a state');
    expect(within(notice()!).getByRole('link')).toHaveAttribute('href', '#/backup');
  });

  it('names both reasons for gaps', async () => {
    api.list = { ...api.list, incomplete: true, left_out: true, other_gaps: true };
    await show();
    expect(notice()).toHaveTextContent('Some earlier versions may be missing');
    expect(notice()).toHaveTextContent('because their path is too long. The backup has them.');
  });

  it('a missing disk is not called an update that passes', async () => {
    api.list = { ...api.list, incomplete: true };
    api.browseError = { kind: 'conflict', message: 'raw', code: 'pool_folder_missing' };
    await show();
    expect(notice()).toBeNull();
    // the past states still open, and the folder is no less gone then
    api.browseError = null;
    await fireEvent.click(screen.getByTestId('explorer-older'));
    await later();
    expect(screen.getByTestId('explorer-past')).toBeInTheDocument();
    expect(notice()).toBeNull();
    await fireEvent.click(screen.getByTestId('explorer-back-to-now'));
    await later();
    expect(notice()).toHaveTextContent('Some earlier versions may be missing');
  });
});

describe('the first list', () => {
  it('is waited for in words, after a moment; then the states are there', async () => {
    const states = api.states;
    without({ reachable: false });
    api.hold = 'refresh';
    await show();
    expect(region()).toBeEmptyDOMElement();
    await later(400);
    expect(notice()).toHaveTextContent('Looking for earlier states…');
    expect(calendar()).toHaveAccessibleDescription('Looking for earlier states…');
    api.states = states;
    api.list = { origin: 'hub', reachable: true, incomplete: false, as_of: at(28, 18, 45) };
    api.release();
    await later();
    expect(notice()).toBeNull();
    expect(calendar()).toHaveAttribute('aria-disabled', 'false');
  });

  it('that is stored says after a few seconds how old it is, only the first time', async () => {
    api.list = { ...api.list, reachable: false, as_of: at(28, 18, 45) };
    api.hold = 'refresh';
    await show();
    await later(2000);
    expect(notice()).toBeNull();
    await later(2000);
    expect(notice()).toHaveTextContent(/The list is from yesterday, 6:45\sPM\. The hub is being asked for a newer one\./);
    api.release();
    await later();
    expect(notice()).toBeNull();
    api.hold = 'refresh';
    await later(REFRESH_MS + 10_000);
    expect(notice()).toBeNull();
    api.release();
  });

  it('is not waited for while the daemon is down', async () => {
    connection.state = 'down';
    await show();
    await later(400);
    expect(notice()).toBeNull();
  });
});

it('the refresh of each minute does not touch the words, so that they are not read out again', async () => {
  api.list = { ...api.list, reachable: false, problem: 'unreachable', incomplete: true };
  await show();
  const changes = vi.fn();
  const watch = new MutationObserver(changes);
  watch.observe(region(), { childList: true, characterData: true, subtree: true, attributes: true });
  api.list = { ...api.list };
  await later(3 * REFRESH_MS);
  expect(api.fake.count('POST', '/v1/explorer/states')).toBeGreaterThan(3);
  expect(changes).not.toHaveBeenCalled();
  watch.disconnect();
});
