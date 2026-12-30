import type { BrowseEntry, BrowseRequest, BrowseView, ListInfo, PathHistoryEntry, PathHistoryRequest, PoolState, RestoreJob, RestorePreview, RestoreRequest, RestoreSummary, StatesRequest } from '../lib/gen/model';
import { setIpc, type IpcError } from '../lib/ipc';
import { FakeIpc } from './fakeIpc';

export const PAGE = 500;

export const entry = (path: string, over: Partial<BrowseEntry> = {}): BrowseEntry => ({
  name: path.split('/').at(-1)!, path, kind: 'file', mtime: '2026-12-20T10:41:00Z', size: 2048, files: 0, status: 'here', ...over,
});
export const dir = (path: string, files: number, over: Partial<BrowseEntry> = {}) => entry(path, { kind: 'dir', size: 0, files, ...over });
export const state = (time: string): PoolState => ({ id: `backup:${time}`, time });

export const version = (id: string, time: string, over: Partial<PathHistoryEntry> = {}): PathHistoryEntry => ({
  id, kind: 'file', source: id.split(':')[0]!, time, size: 2048, files: 0, current: id === 'current', reachable: true, ...over,
});
/** With lines of its own but no entries it is that of an older daemon. */
export const preview = (over: Partial<RestorePreview> = {}): RestorePreview => ({
  back: 0, changed: 0, unchanged: 0, dirs: 0, stay: 0, refused: 0, reasons: [], refused_entries: over.reasons ? undefined : [], newer_kept: 0, bytes: 2048, free_bytes: 1e12, fits: true,
  reachable: true, keep_versions_s: 7 * 86400, in_sync: true, paused: false, conflicts: 0, name: '', ...over,
});
export const summary = (over: Partial<RestoreSummary> = {}): RestoreSummary => ({
  target: '/home/u/docs', source: 'backup:x', files: 0, dirs: 0, links: 0, replaced: 0, unchanged: 0, bytes: 0, skipped: [], skipped_entries: over.skipped ? undefined : [], ...over,
});
export const job = (over: Partial<RestoreJob> = {}): RestoreJob => ({
  id: 'j1', pool: 'docs', state: 'running', request: { pool: 'p1', paths: ['budget.ods'], version: 'backup:x', in_place: true }, files: 0, ...over,
});
const NO_JOB = job({ id: '', state: '', request: { pool: 'docs', paths: [] } });

/** The answers of the daemon for the explorer of the pool p1, named docs. The fields can be changed at any time. */
export class ExplorerApi {
  fake = new FakeIpc();
  states: PoolState[] = [];
  list: ListInfo = { origin: 'hub', reachable: true, incomplete: false, as_of: '2026-12-24T16:20:00Z' };
  /** The rows by folder; with "@<state>" behind it those of a past state. Deleted ones are left out by themselves. */
  rows: Record<string, BrowseEntry[]> = {};
  /** The hits of every search, and whether there are more. */
  hits: BrowseEntry[] = [];
  moreHits = false;
  history: PathHistoryEntry[] = [];
  statesError: IpcError | null = null;
  browseError: IpcError | null = null;
  historyError: IpcError | null = null;
  /** The questions of this kind wait for release(). */
  hold: '' | 'browse' | 'refresh' | 'preview' | 'start' = '';
  browsed: BrowseRequest[] = [];
  moreHistory = false;
  /** What a restore would do; the error can depend on the request. */
  preview = preview();
  previewError: IpcError | ((b: RestoreRequest) => IpcError | null) | null = null;
  startError: IpcError | null = null;
  /** What the daemon says of the restore. A start sets it. */
  job = NO_JOB;
  poolPath = '/home/u/docs';
  /** The folders of the other pools of this device. */
  otherPools: string[] = [];
  previewed: RestoreRequest[] = [];
  started: RestoreRequest[] = [];
  #held: (() => void)[] = [];

  constructor() {
    this.fake.on('POST', '/v1/explorer/states', async (b: StatesRequest) => {
      if (b.refresh) await this.#gate('refresh');
      if (this.statesError) throw this.statesError;
      return { pool: 'docs', pool_id: 'p1', states: this.states, list: this.list };
    });
    this.fake.on('POST', '/v1/explorer/browse', async (b: BrowseRequest) => {
      this.browsed.push(b);
      await this.#gate('browse');
      if (this.browseError) throw this.browseError;
      if (b.at && !this.states.some((s) => s.id === b.at)) throw { kind: 'not_found', message: 'raw', code: 'state-gone' } satisfies IpcError;
      return this.#browse(b);
    });
    this.fake.on('POST', '/v1/explorer/history', (b: PathHistoryRequest) => {
      if (this.historyError) throw this.historyError;
      const kind = Object.values(this.rows).flat().find((r) => r.path === b.path)?.kind ?? 'file';
      return { path: b.path, kind, entries: this.history.slice(b.offset ?? 0), more: this.moreHistory };
    });
    this.fake.on('GET', '/v1/pools', () => [{ id: 'p1', name: 'docs', path: this.poolPath }, ...this.otherPools.map((path, i) => ({ id: `q${i}`, name: `other ${i}`, path }))]);
    this.fake.on('POST', '/v1/restore/preview', async (b: RestoreRequest) => {
      this.previewed.push(b);
      await this.#gate('preview');
      const e = typeof this.previewError === 'function' ? this.previewError(b) : this.previewError;
      if (e) throw e;
      return this.preview;
    });
    this.fake.on('POST', '/v1/restore/start', async (b: RestoreRequest) => {
      this.started.push(b);
      await this.#gate('start');
      if (this.startError) throw this.startError;
      return (this.job = job({ id: `j${this.started.length}`, request: b }));
    });
    this.fake.on('POST', '/v1/restore/cancel', () => this.job);
    this.fake.on('GET', '/v1/restore/job', () => this.job);
    setIpc(this.fake);
  }

  /** The restore that runs ends; it is seen at the next look, within a second. */
  end(over: Partial<RestoreJob>): void {
    this.job = { ...this.job, state: 'done', ...over };
  }

  release(): void {
    this.hold = '';
    this.#held.splice(0).forEach((f) => f());
  }

  async #gate(kind: string): Promise<void> {
    if (this.hold === kind) await new Promise<void>((res) => this.#held.push(res));
  }

  #browse(b: BrowseRequest): BrowseView {
    const found = b.search ? this.hits : (b.at && this.rows[`${b.dir}@${b.at}`]) || this.rows[b.dir] || [];
    const all = found.filter((e) => b.deleted || e.status !== 'deleted');
    const from = b.offset ?? 0;
    return {
      dir: b.dir, at: b.at ?? '', entries: all.slice(from, from + PAGE), total: all.length, bytes: 0, files: all.length,
      more: b.search ? this.moreHits : all.length > from + PAGE,
    };
  }
}
