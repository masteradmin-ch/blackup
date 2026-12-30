// The guards of the flow itself, without the buttons that are off as well. The rest is in
// views/parts/explorer/restore.test.ts.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ExplorerApi, job, preview, state } from '../test/explorerApi';
import { Explorer } from './explorer.svelte';
import { CodeRestoreRunning } from './gen/model';
import { _resetDismissedForTests } from './poolRestore.svelte';
import { _resetLeftForTests, isInside, RestoreFlow } from './restoreFlow.svelte';
import type { Choice } from './restoreText';
import { connection } from './stores/connection.svelte';

const later = (ms = 0) => vi.advanceTimersByTimeAsync(ms);
const reset: Choice = { action: 'inPlace', path: 'a.txt', name: '', folder: false, link: false, version: 'v1', time: '2026-12-20T10:00:00Z', when: 'then' };
let api: ExplorerApi;
let explorer: Explorer;
let flow: RestoreFlow;

beforeEach(async () => {
  vi.useFakeTimers({ now: new Date(2026, 11, 29) });
  _resetDismissedForTests();
  _resetLeftForTests();
  connection.state = 'up';
  connection.apiLevel = 6;
  api = new ExplorerApi();
  api.states = [state('2026-12-20T10:00:00Z')];
  api.preview = preview({ changed: 1 });
  explorer = new Explorer('p1');
  flow = new RestoreFlow('p1', explorer);
  await later();
});
afterEach(() => {
  flow.destroy();
  explorer.destroy();
  vi.useRealTimers();
});

describe('nothing is started twice', () => {
  it('two questions at once are one', async () => {
    void flow.ask(reset);
    void flow.ask(reset);
    await later();
    void flow.ask({ ...reset, action: 'beside' }); // while the question is open
    await later();
    expect(api.previewed).toHaveLength(1);
    expect(api.started).toHaveLength(0);
  });

  it('two answers are one job, and it cannot be taken back while it starts', async () => {
    await flow.ask(reset);
    api.hold = 'start';
    void flow.confirm();
    void flow.confirm();
    await later();
    flow.cancel();
    expect(flow.question).not.toBeNull();
    api.release();
    await later();
    expect(api.started).toHaveLength(1);
    expect(flow.question).toBeNull();
  });

  it('one that runs by now is told, without asking the daemon', async () => {
    await flow.ask(reset);
    await explorer.restore.start({ pool: 'p1', paths: ['b'], version: 'v1', in_place: true });
    await flow.confirm();
    expect(api.started).toHaveLength(1);
    expect(explorer.restore.error).toMatchObject({ code: CodeRestoreRunning });
    api.end({});
    await later(1000);
    expect(explorer.restore.error).toBeNull();
  });
});

describe('leaving the tab while a restore is only being asked for', () => {
  const beside: Choice = { ...reset, action: 'beside' };
  const leaveTab = () => {
    flow.destroy();
    explorer.destroy();
  };
  const comeBack = async () => {
    explorer = new Explorer('p1');
    flow = new RestoreFlow('p1', explorer);
    await later();
  };

  it('a copy goes on, and is there on coming back', async () => {
    api.preview = preview({ back: 1, name: 'a_1.txt' });
    api.hold = 'preview';
    void flow.ask(beside);
    await later();
    leaveTab();
    api.release();
    await later();
    expect(api.started).toEqual([{ pool: 'p1', paths: ['a.txt'], version: 'v1', beside: true }]);
    await comeBack();
    expect(explorer.restore.running).toBe(true);
  });

  it('back before it is asked for: the same is not asked for twice, and the job is seen', async () => {
    api.preview = preview({ back: 1, name: 'a_1.txt' });
    api.hold = 'preview';
    void flow.ask(beside);
    await later();
    leaveTab();
    await comeBack();
    expect([flow.off, flow.isAsking(beside)]).toEqual([true, true]);
    void flow.ask(beside);
    api.release();
    await later();
    expect([api.previewed.length, api.started.length]).toEqual([1, 1]);
    expect(explorer.restore.running).toBe(true);
    expect(flow.asking).toBeNull();
  });

  it('why it did not start is said on coming back, once', async () => {
    api.preview = preview({ back: 1, name: 'a_1.txt', fits: false });
    api.hold = 'preview';
    void flow.ask(beside);
    await later();
    leaveTab();
    api.release();
    await later();
    await comeBack();
    expect(flow.message).toMatchObject({ kind: 'space' });
    expect(flow.off).toBe(false); // it can be tried again
    leaveTab();
    await comeBack();
    expect(flow.message).toBeNull();
  });

  it('a large one is asked about on coming back', async () => {
    api.preview = preview({ back: 1, name: 'a_1.txt', bytes: 2e9 });
    api.hold = 'preview';
    void flow.ask(beside);
    await later();
    leaveTab();
    api.release();
    await later();
    expect(api.started).toEqual([]);
    await comeBack();
    expect(flow.question?.choice).toEqual(beside);
  });

  it('refused because another one runs: said, until that one has ended', async () => {
    api.preview = preview({ back: 1, name: 'a_1.txt' });
    api.startError = { kind: 'conflict', message: 'raw', code: CodeRestoreRunning };
    api.job = job({ id: 'other' });
    api.hold = 'preview';
    void flow.ask(beside);
    await later();
    leaveTab();
    api.release();
    await later();
    await comeBack();
    expect(flow.message).toMatchObject({ kind: 'error', error: { code: CodeRestoreRunning } });
    api.end({ finished: new Date(Date.now() + 500).toISOString() });
    await later(1000);
    expect([flow.message, explorer.restore.job!.state]).toEqual([null, 'done']);
  });

  it('started after all, only the answer was late: no error on coming back', async () => {
    api.preview = preview({ back: 1, name: 'a_1.txt' });
    api.startError = { kind: 'timeout', message: 'raw', code: null };
    api.hold = 'preview';
    void flow.ask(beside);
    await later();
    leaveTab();
    api.job = job({ request: { pool: 'p1', paths: ['a.txt'], version: 'v1', beside: true }, started: new Date().toISOString() });
    api.release();
    await later();
    await comeBack();
    expect([flow.message, explorer.restore.running]).toEqual([null, true]);
  });

  it('a reset is dropped', async () => {
    api.hold = 'preview';
    void flow.ask(reset);
    await later();
    leaveTab();
    api.release();
    await later();
    await comeBack();
    expect([flow.question, flow.off, api.started.length]).toEqual([null, false, 0]);
  });
});

it.each([
  ['/a/pool', '/a/pool', true], ['/a/pool/x', '/a/pool/', true], ['/a/pool/', '/a/pool', true], ['/x', '/', true],
  ['/a/pool2', '/a/pool', false], ['/a', '/a/pool', false],
])('%s in %s: %s', (path, folder, inside) => {
  expect(isInside(path, folder)).toBe(inside);
});
