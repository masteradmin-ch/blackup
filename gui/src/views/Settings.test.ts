import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, fireEvent, waitFor, within } from '@testing-library/svelte';
import Settings from './Settings.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc, settle } from '../test/fakeIpc';
import { connection } from '../lib/stores/connection.svelte';
import { _resetTopicsForTests, reloadTopics } from '../lib/stores/topics.svelte';
import { _resetUpdateForTests, update } from '../lib/stores/update.svelte';

vi.mock('../lib/desktop.svelte', () => ({ refreshTray: vi.fn(async () => {}), applySettings: vi.fn() }));

const statusView = { version: 'v0.7.0', api_level: 5, device_id: 'SELF-ID', device_name: 'desktop', syncthing: { running: true, pid: 1, version: 'v2.1.3', restarts: 0 }, pools: [] };
const traffic = { note: '', devices: [{ device: 'L', name: 'laptop', today: { in: 1, out: 2 }, week: { in: 3, out: 4 }, total: { in: 5, out: 6 } }] };

/** jsdom has neither; the tests say what is visible and when something grows. */
let seen: ((visible: boolean) => void)[] = [];
let grown: (() => void)[] = [];
let calm = false;
const scrolls: { el: Element; options: ScrollIntoViewOptions }[] = [];

beforeEach(() => {
  _resetTopicsForTests();
  _resetUpdateForTests();
  connection.state = 'up';
  connection.apiLevel = 5;
  seen = [];
  grown = [];
  calm = false;
  scrolls.length = 0;
  vi.stubGlobal('IntersectionObserver', class {
    constructor(cb: (e: { isIntersecting: boolean }[]) => void) { seen.push((v) => cb([{ isIntersecting: v }])); }
    observe() {}
    disconnect() {}
  });
  vi.stubGlobal('ResizeObserver', class {
    constructor(cb: () => void) { this.cb = cb; }
    cb: () => void;
    observe() { grown.push(this.cb); this.cb(); } // as browsers do: once right away
    disconnect() { grown = grown.filter((c) => c !== this.cb); }
  });
  vi.stubGlobal('matchMedia', () => ({ matches: calm, addEventListener() {}, removeEventListener() {} }));
  vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element, o) {
    scrolls.push({ el: this, options: o as ScrollIntoViewOptions });
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function setup(routes: Record<string, unknown> = {}) {
  const fake = makeFakeIpc({
    'GET /v1/status': () => statusView,
    'GET /v1/device/addresses': () => ({ addresses: [], pools: [] }),
    'GET /v1/update': () => ({ enabled: true, current: 'v0.7.0', latest: '', available: false }),
    'GET /v1/stats': () => traffic,
    ...routes,
  });
  setIpc(fake);
  return fake;
}

const headings = () => screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent);
const SECTIONS = ['This device', 'Appearance', 'Start and notifications', 'Updates', 'Traffic', 'Advanced'];
const heading = (name: string) => screen.getByRole('heading', { level: 2, name });

describe('Settings', () => {
  it('is one page with its sections in this order', async () => {
    setup();
    render(Settings);
    await settle();
    expect(screen.getByRole('heading', { level: 1, name: 'Settings' })).toBeInTheDocument();
    expect(headings()).toEqual(SECTIONS);
  });

  it('asks blackup for its status once for all sections, and beside the updates', async () => {
    const fake = setup();
    render(Settings);
    await settle();
    expect([fake.count('GET', '/v1/status'), fake.count('GET', '/v1/update')]).toEqual([1, 1]);
    expect(screen.getByLabelText('Device name')).toHaveValue('desktop');
    expect(screen.getByTestId('versions')).toHaveTextContent('v0.7.0');
    await reloadTopics(['status']);
    expect([fake.count('GET', '/v1/status'), fake.count('GET', '/v1/update')]).toEqual([2, 2]);
  });

  it('neither scrolls nor takes the focus without a section', async () => {
    setup();
    render(Settings);
    await settle();
    expect(document.body).toHaveFocus();
    expect(scrolls).toEqual([]);
  });

  it.each([['device', 'This device'], ['updates', 'Updates'], ['traffic', 'Traffic']] as const)('/%s scrolls to its section and focuses its heading', async (section, name) => {
    setup();
    render(Settings, { section });
    await settle();
    expect(heading(name)).toHaveFocus();
    expect(scrolls[0]).toEqual({ el: heading(name), options: { block: 'start', behavior: 'smooth' } });
  });

  it('does so too when the page is already open, without motion if the user wants none', async () => {
    calm = true;
    setup();
    const { rerender } = render(Settings);
    await settle();
    await rerender({ section: 'traffic' });
    await settle();
    expect(heading('Traffic')).toHaveFocus();
    expect(scrolls.map((s) => s.options.behavior)).toEqual(['auto']);
    await rerender({ section: 'device' });
    await settle();
    expect(heading('This device')).toHaveFocus();
  });

  it('stays at the section while what is above it loads, until the user moves', async () => {
    setup();
    render(Settings, { section: 'traffic' });
    await settle();
    scrolls.length = 0;
    grown.forEach((g) => g());
    expect(scrolls).toEqual([{ el: heading('Traffic'), options: { block: 'start' } }]);
    const field = screen.getByLabelText('Device name');
    field.focus();
    grown.forEach((g) => g());
    expect(field).toHaveFocus();
    await fireEvent.wheel(window);
    expect(grown).toEqual([]);
  });

  it('asks for the traffic only when its section is visible, and again when it comes back', async () => {
    const fake = setup();
    render(Settings);
    await settle();
    expect(fake.count('GET', '/v1/stats')).toBe(0);
    seen.forEach((s) => s(false));
    await settle();
    expect(fake.count('GET', '/v1/stats')).toBe(0);
    seen.forEach((s) => s(true));
    expect(await screen.findByText('laptop')).toBeInTheDocument();
    expect(fake.count('GET', '/v1/stats')).toBe(1);
    await reloadTopics(['status', 'pools']); // not with every change elsewhere
    expect(fake.count('GET', '/v1/stats')).toBe(1);
    seen.forEach((s) => s(false));
    await settle();
    seen.forEach((s) => s(true));
    await settle();
    expect(fake.count('GET', '/v1/stats')).toBe(2);
  });

  describe('traffic is asked only while somebody can see it', () => {
    let shown: DocumentVisibilityState = 'visible';
    beforeEach(() => {
      shown = 'visible';
      vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => shown);
    });
    const look = async (visible: boolean) => {
      seen.forEach((s) => s(visible));
      await settle();
    };
    const tray = async (hidden: boolean) => {
      shown = hidden ? 'hidden' : 'visible';
      document.dispatchEvent(new Event('visibilitychange'));
      await settle();
    };

    it.each([['scrolled away', look, false, true], ['closed to the tray', tray, true, false]] as const)('a failed load is not repeated once %s, not even after a reconnect', async (_, turn, away, back) => {
      const fake = setup({ 'GET /v1/stats': () => { throw { kind: 'internal', message: 'boom', code: null }; } });
      render(Settings);
      await settle();
      const asked = () => fake.count('GET', '/v1/stats');
      vi.useFakeTimers();
      seen.forEach((s) => s(true));
      await vi.advanceTimersByTimeAsync(0);
      expect(asked()).toBe(1);
      (turn as (v: boolean) => void)(away);
      await vi.advanceTimersByTimeAsync(300_000);
      await reloadTopics('all');
      expect(asked()).toBe(1);
      (turn as (v: boolean) => void)(back);
      await vi.advanceTimersByTimeAsync(0);
      expect(asked()).toBe(2);
    });

    it('keeps showing the last numbers meanwhile', async () => {
      const fake = setup();
      render(Settings);
      await settle();
      await look(true);
      await tray(true);
      await reloadTopics('all');
      expect(screen.getByText('laptop')).toBeInTheDocument();
      expect(fake.count('GET', '/v1/stats')).toBe(1);
    });

    it('not at all while the window is hidden', async () => {
      shown = 'hidden';
      const fake = setup();
      render(Settings);
      await settle();
      await look(true);
      expect(fake.count('GET', '/v1/stats')).toBe(0);
      await tray(false);
      expect(fake.count('GET', '/v1/stats')).toBe(1);
    });
  });

  describe('says why something is old only when it knows', () => {
    const section = (name: string) => document.querySelector(`[data-section="${name}"]`)!;
    const BETWEEN = [
      ['connecting', () => { connection.state = 'connecting'; }],
      ['restarting for the update', () => { update.running = true; connection.state = 'down'; }],
    ] as const;

    it.each(BETWEEN)('%s: the values are the last known ones, no reason given', async (_, become) => {
      setup();
      render(Settings);
      await settle();
      seen.forEach((s) => s(true));
      await screen.findByText('laptop');
      become();
      await settle();
      for (const name of ['device', 'traffic']) {
        expect(within(section(name) as HTMLElement).getByText('Last known.')).toBeInTheDocument();
      }
      expect(document.body).not.toHaveTextContent('not running');
    });

    it.each(BETWEEN)('%s with nothing loaded yet claims neither', async (_, become) => {
      become();
      setup();
      render(Settings);
      await settle();
      seen.forEach((s) => s(true));
      await settle();
      expect(document.body).not.toHaveTextContent(/last known|not running/i);
      expect(section('traffic')).toHaveTextContent('Loading…');
    });

    it('not running with nothing loaded: says so without "last known"', async () => {
      connection.state = 'down';
      setup();
      render(Settings);
      await settle();
      seen.forEach((s) => s(true));
      await settle();
      expect(document.body).not.toHaveTextContent(/last known/i);
      expect(section('traffic')).toHaveTextContent('Not known, blackup is not running.');
    });
  });

  it('keeps what is half typed when the daemon reports news', async () => {
    let status = statusView;
    let addresses = ['tcp://203.0.113.5:22000'];
    setup({ 'GET /v1/status': () => status, 'GET /v1/device/addresses': () => ({ addresses, pools: [] }) });
    render(Settings);
    const name = await screen.findByLabelText('Device name');
    const area = screen.getByLabelText(/Fixed addresses/);
    const path = await screen.findByLabelText('blackup program');
    await waitFor(() => expect(name).toHaveValue('desktop'));
    await fireEvent.input(name, { target: { value: 'des' } });
    await fireEvent.input(area, { target: { value: 'tcp://2' } });
    await fireEvent.input(path, { target: { value: '/opt/x' } });
    status = { ...statusView, device_name: 'renamed elsewhere' };
    addresses = [];
    await reloadTopics('all');
    await settle();
    expect(name).toHaveValue('des');
    expect(area).toHaveValue('tcp://2');
    expect(path).toHaveValue('/opt/x');
  });

  it('a field the user has not touched follows the daemon', async () => {
    let status = statusView;
    setup({ 'GET /v1/status': () => status });
    render(Settings);
    const name = await screen.findByLabelText('Device name');
    await waitFor(() => expect(name).toHaveValue('desktop'));
    status = { ...statusView, device_name: 'study' };
    await reloadTopics(['status']);
    await settle();
    expect(name).toHaveValue('study');
  });

  it('claims nothing as current without a connection', async () => {
    setup({ 'GET /v1/device/addresses': () => ({ addresses: ['tcp://203.0.113.5:22000'], pools: [{ pool: 'projects', announced: true }] }),
      'GET /v1/update': () => ({ enabled: true, current: 'v0.7.0', latest: 'v0.7.0', available: false, checked_at: '2026-12-28T10:00:00Z' }) });
    render(Settings);
    await settle();
    seen.forEach((s) => s(true));
    await screen.findByText('laptop');
    expect(screen.getByText('announced in projects')).toBeInTheDocument();
    connection.state = 'down';
    await settle();
    expect(screen.queryByText('announced in projects')).toBeNull();
    expect(screen.getByTestId('update-state')).toHaveTextContent(/^Last known: blackup is up to date/);
    for (const section of ['device', 'traffic']) {
      expect(document.querySelector(`[data-section="${section}"]`)).toHaveTextContent('Last known, blackup is not running.');
    }
    const versions = screen.getByTestId('versions');
    expect(within(versions).queryByText('v0.7.0')).toBeNull();
    expect(within(versions).getAllByText('—')).toHaveLength(2);
    expect(within(versions).getByText('0.4.0-test')).toBeInTheDocument(); // this window's own
  });

  it.each([
    ['the device', 'GET /v1/status', () => statusView, () => screen.getByDisplayValue('desktop')],
    ['the addresses', 'GET /v1/device/addresses', () => ({ addresses: ['tcp://203.0.113.5:22000'], pools: [] }), () => screen.getByDisplayValue('tcp://203.0.113.5:22000')],
    ['the traffic', 'GET /v1/stats', () => traffic, () => screen.getByText('laptop')],
    ['the update state', 'GET /v1/update', () => ({ enabled: true, current: 'v0.7.0', latest: '', available: false }), () => screen.getByText('Not checked yet.')],
  ])('offers to try again when %s could not be loaded', async (_, route, answer, loaded) => {
    let works = false;
    setup({ [route]: () => { if (!works) throw { kind: 'internal', message: 'boom', code: null }; return answer(); } });
    render(Settings);
    await settle();
    seen.forEach((s) => s(true));
    await screen.findAllByText('boom');
    works = true;
    for (const b of screen.getAllByRole('button', { name: 'Try again' })) await fireEvent.click(b);
    await waitFor(() => expect(loaded()).toBeInTheDocument());
    expect(screen.queryByText('boom')).toBeNull();
  });
});
