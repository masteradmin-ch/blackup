// The state of the tab "Earlier versions": which folder of the pool is shown, in which state or for
// which search, and the history of one path. explorerText.ts has the words for it, poolRestore.svelte.ts
// the restore.
import { explorerBrowse, explorerHistory, explorerStates, toApiError, type ApiError } from './api';
import { CodePoolFolderMissing, CodeStateGone, type BrowseEntry, type ListInfo, type PathHistoryEntry, type PathHistoryView, type PoolState, type RestoreJob } from './gen/model';
import { Latest } from './latest';
import { readPages } from './pages';
import { PoolRestore } from './poolRestore.svelte';
import { connection } from './stores/connection.svelte';

export const REFRESH_MS = 60_000;
export const SEARCH_MS = 200;

/** Tells the entries of one history apart: versions of conflict copies can share an ID with the file's own. */
export const historyKey = (e: PathHistoryEntry): string => JSON.stringify([e.id, e.name ?? '']);

/** A question that is not asked now, see Explorer.#mayAsk. */
const POSTPONED = Symbol('postponed');

/**
 * Create it while a component is set up, one for each pool, and destroy() it with the component. The
 * fields are for reading; only showDeleted is set directly. Nothing is asked while the window is
 * hidden or the daemon is down; what was due then is asked when both are back.
 */
export class Explorer {
  readonly restore: PoolRestore;

  /** The pool's name, '' until the first answer. */
  pool = $state('');
  /** The newest first. */
  states = $state.raw<PoolState[]>([]);
  /** Where the states come from; null until the first answer. */
  list = $state.raw<ListInfo | null>(null);
  statesError = $state.raw<ApiError | null>(null);
  /** The hub is being asked for a newer list. */
  refreshing = $state(false);
  /** It has been asked once, with or without success. Before that "no list" only means "not yet". */
  asked = $state(false);

  /** The ID of the state shown. '' and nothing else means now. */
  at = $state('');
  /** The folder shown, '' for the pool. */
  dir = $state('');
  /** The text in the search field. */
  search = $state('');
  /** The text searched for, '' if a folder is shown: search, without blanks around, a moment later. */
  query = $state('');
  /** The state shown did not exist any more, so now is shown instead; until the next step. */
  stateGone = $state(false);

  /** While loading they are still those of the question before. */
  rows = $state.raw<BrowseEntry[]>([]);
  /** Rows follow: loadMore(), or for a search only that there are more hits. */
  more = $state(false);
  /** Of all pages; and what is below the folder. */
  total = $state(0);
  bytes = $state(0);
  files = $state(0);
  loadingMore = $state(false);
  /** Of the rows. If there are rows all the same, they are the last ones known. */
  error = $state.raw<ApiError | null>(null);

  /** The path whose history is open. */
  open = $state<string | null>(null);
  history = $state.raw<PathHistoryView | null>(null);
  loadingMoreHistory = $state(false);
  historyError = $state.raw<ApiError | null>(null);

  #id: string;
  #showDeleted = $state(true);
  #question = $derived(JSON.stringify([this.at, this.query ? '' : this.dir, this.query, this.#showDeleted]));
  /** The question that rows or error answer. */
  #answered = $state('');
  /** The state shown as it was last known: the list may no longer have it. */
  #lastKnown = $state.raw<PoolState | null>(null);
  #index = $derived(this.states.findIndex((s) => s.id === this.at));

  /** How many rows and entries a new reading must bring at least, so that none that is shown goes. */
  #wantRows = 1;
  #wantHistory = 1;
  #latestStates = new Latest();
  #latestRows = new Latest();
  #latestHistory = new Latest();
  #refresh: Promise<void> | null = null;
  #minute: ReturnType<typeof setTimeout> | undefined;
  #typing: ReturnType<typeof setTimeout> | undefined;
  /** The path given at the start, until the person's next step. */
  #sought = $state('');
  /** The list with which its folder was last read to the end without finding it; null: not yet. */
  #notFoundIn = $state.raw<string | null>(null);
  /** How many rows that list had. */
  #notFoundOf = 0;
  #started = false;
  #waiting = false;
  #gone = false;
  #unwatch: () => void;

  /** path: a file whose folder is shown, read as far as its row, with its history open. */
  constructor(poolId: string, path = '') {
    this.#id = poolId;
    if (path) {
      this.dir = path.split('/').slice(0, -1).join('/');
      this.open = path;
      this.#sought = path;
    }
    this.restore = new PoolRestore(poolId, () => void this.#reload());
    document.addEventListener('visibilitychange', this.#wake);
    this.#unwatch = $effect.root(() => {
      let up = connection.state === 'up';
      $effect(() => {
        const was = up;
        up = connection.state === 'up';
        if (!up || was) return;
        this.#waiting = true; // it may be another daemon by now
        void this.restore.look();
        this.#wake();
      });
    });
    void this.restore.look();
    void this.#start();
  }

  get job(): RestoreJob | null { return this.restore.job; }
  /** The answer to the current question is not here yet. */
  get loading(): boolean { return this.#question !== this.#answered; }
  get historyLoading(): boolean { return this.open !== null && !this.history && !this.historyError; }
  /** The state shown, null for now. Whether it is now says only `at`: a state nobody has listed is null too. */
  get current(): PoolState | null { return this.at === '' ? null : this.states[this.#index] ?? this.#lastKnown; }
  get canOlder(): boolean { return this.#older !== undefined; }
  get canNewer(): boolean { return this.at !== ''; }
  /**
   * The path given at the start has no row, though its folder was read to the end after the hub had
   * been asked. Not while there is an error or deleted files are hidden; over with the next step.
   */
  get pathMissing(): boolean {
    return this.#sought !== '' && this.#notFoundIn !== null && this.#showDeleted && !this.error && !this.rows.some(this.#isSought);
  }
  get showDeleted(): boolean { return this.#showDeleted; }
  set showDeleted(yes: boolean) {
    this.#showDeleted = yes;
    this.#ask();
  }

  older(): void {
    if (this.#older) this.goState(this.#older.id);
  }
  /** From the newest state to now. */
  newer(): void {
    if (this.canNewer) this.goState(this.states[this.#index - 1]?.id ?? '');
  }
  now(): void {
    this.goState('');
  }
  /** dir: go to this folder too, which ends a search. */
  goState(id: string, dir?: string): void {
    const from = this.history?.entries.find((e) => e.id === id);
    this.#lastKnown = this.states.find((s) => s.id === id) ?? (from ? { id, time: from.time } : null);
    this.at = id;
    if (dir === undefined) this.#step();
    else this.goDir(dir);
  }
  goDir(path: string): void {
    clearTimeout(this.#typing);
    this.dir = path;
    this.search = this.query = '';
    this.#step();
  }
  setSearch(text: string): void {
    this.search = text;
    clearTimeout(this.#typing);
    if (this.#gone) return;
    this.#typing = setTimeout(() => {
      if (this.query === text.trim()) return;
      this.query = text.trim();
      this.#step();
    }, SEARCH_MS);
  }

  /** Opens the history of a path, or closes it. */
  toggle(path: string): void {
    this.#show(this.open === path ? null : path);
  }

  async loadMore(): Promise<void> {
    if (!this.more || this.query || this.loading || this.loadingMore) return;
    this.loadingMore = true;
    this.#wantRows = this.rows.length + 1;
    const question = this.#question;
    await this.#loadRows(this.rows);
    if (question === this.#question) this.loadingMore = false;
  }

  async loadMoreHistory(): Promise<void> {
    if (!this.history?.more || this.loadingMoreHistory) return;
    this.loadingMoreHistory = true;
    this.#wantHistory = this.history.entries.length + 1;
    const path = this.open;
    await this.#loadHistory(this.history.entries);
    if (path === this.open) this.loadingMoreHistory = false;
  }

  /**
   * Asks the hub for a newer list and reads everything shown again, in its place. Runs by itself every
   * minute. If the hub is being asked already, which can take minutes, the reading does not wait for it.
   */
  refresh(): Promise<void> {
    if (this.#refresh) return Promise.all([this.#refresh, this.#reload()]).then(() => {});
    this.#refresh = this.#doRefresh().finally(() => (this.#refresh = null));
    return this.#refresh;
  }

  destroy(): void {
    this.#gone = true;
    clearTimeout(this.#minute);
    clearTimeout(this.#typing);
    document.removeEventListener('visibilitychange', this.#wake);
    this.#unwatch();
    for (const l of [this.#latestStates, this.#latestRows, this.#latestHistory]) l.drop();
    this.restore.destroy();
  }

  get #older(): PoolState | undefined {
    return this.at !== '' && this.#index < 0 ? undefined : this.states[this.#index + 1]; // now has the index -1
  }

  /** The pool may have the name in the other Unicode form. */
  #isSought = (e: BrowseEntry): boolean => e.path.normalize() === this.#sought.normalize();

  /** Whether a question may be asked now; if not, it is asked by #wake. */
  #mayAsk(): boolean {
    if (this.#gone) return false;
    if (document.visibilityState !== 'hidden' && connection.state === 'up') return true;
    this.#waiting = true;
    return false;
  }

  #wake = (): void => {
    if (!this.#waiting || !this.#mayAsk()) return;
    this.#waiting = false;
    void (this.#started ? this.refresh() : this.#start());
  };

  /** What this device knows is shown at once, then the hub is asked. */
  async #start(): Promise<void> {
    if (!this.#mayAsk()) return;
    this.#started = true;
    await Promise.all([this.#loadStates(false), this.#reload()]);
    await this.refresh();
  }

  async #doRefresh(): Promise<void> {
    clearTimeout(this.#minute);
    if (!this.#mayAsk()) return;
    this.refreshing = true;
    await this.#loadStates(true);
    this.refreshing = false;
    if (this.#gone) return;
    this.asked = true;
    await this.#reload();
    // counted from here, because the daemon does not ask the hub twice within a minute
    if (!this.#gone) this.#minute = setTimeout(() => void this.refresh(), REFRESH_MS);
  }

  /** The person went somewhere else. */
  #step(): void {
    this.stateGone = false;
    this.#sought = '';
    this.#notFoundIn = null;
    this.#show(null);
    this.#ask();
  }

  #ask(): void {
    this.loadingMore = false;
    this.#wantRows = 1;
    void this.#loadRows();
  }

  #show(path: string | null): void {
    this.open = path;
    this.history = null;
    this.historyError = null;
    this.loadingMoreHistory = false;
    this.#wantHistory = 1;
    void this.#loadHistory();
  }

  async #reload(): Promise<void> {
    await Promise.all([this.#loadRows(), this.#loadHistory()]);
  }

  async #loadStates(refresh: boolean): Promise<void> {
    if (!this.#mayAsk()) return;
    const newest = this.#latestStates.begin();
    try {
      const v = await explorerStates({ pool: this.#id, refresh });
      if (!newest()) return;
      this.pool = v.pool;
      this.#lastKnown = v.states.find((s) => s.id === this.at) ?? this.current;
      this.states = v.states;
      this.list = v.list;
      this.statesError = null;
    } catch (e) {
      if (newest()) this.statesError = toApiError(e);
    }
  }

  /** have: rows to go on from; without them everything is read again. */
  async #loadRows(have?: BrowseEntry[]): Promise<void> {
    const newest = this.#latestRows.begin();
    const { at, query } = this;
    const dir = query ? '' : this.dir; // a search is for the whole pool
    const question = this.#question;
    // The path given at the start may be on a later page. All of a large folder is read for it only if
    // the list is another one than last time, or has another number of rows.
    const list = JSON.stringify([this.list?.origin, this.list?.as_of, this.list?.reachable]);
    const asked = this.asked; // before that the hub's list may still bring the path
    let seek = !have && this.#sought !== '' && this.#showDeleted;
    let firstPage = 0;
    try {
      const { items, last } = await readPages({
        ask: async (offset) => {
          if (!newest() || !this.#mayAsk()) throw POSTPONED;
          const v = await explorerBrowse({ pool: this.#id, dir, at, search: query, deleted: this.#showDeleted, offset });
          if (offset === 0) {
            firstPage = v.entries.length;
            if (this.#notFoundIn === list && this.#notFoundOf === v.total) seek = false;
          }
          return v;
        },
        items: (v) => v.entries,
        key: (e) => e.path,
        want: query ? 1 : this.#wantRows,
        until: (e) => !seek || this.#isSought(e),
        have,
      });
      if (!newest()) return;
      const missing = seek && !items.some(this.#isSought);
      if (seek) {
        this.#notFoundIn = missing && asked ? list : null;
        this.#notFoundOf = last.total;
      }
      // read for nothing: only what the person asked for stays
      const keep = missing ? Math.max(firstPage, this.#wantRows) : items.length;
      this.rows = items.slice(0, keep);
      this.#wantRows = Math.max(1, this.rows.length);
      this.more = last.more || keep < items.length;
      this.total = last.total;
      this.bytes = last.bytes;
      this.files = last.files;
      this.error = null;
      if (!query) this.dir = last.dir; // the pool may have the name in another Unicode form
      this.#answered = this.#question;
    } catch (e) {
      if (e === POSTPONED || !newest()) return;
      const err = toApiError(e);
      if (err.code === CodeStateGone && at !== '') return this.#leaveState();
      // the rows of another question must not pass for the answer, nor those of a disk that is gone
      if (question !== this.#answered || err.code === CodePoolFolderMissing) {
        this.rows = [];
        this.more = false;
        this.total = this.bytes = this.files = 0;
        this.#wantRows = 1;
      }
      this.error = err;
      this.#answered = question;
    }
  }

  async #leaveState(): Promise<void> {
    const old = this.#index >= 0 && !this.refreshing; // the states are older than the answer, and no newer ones are coming
    this.at = '';
    this.stateGone = true;
    await Promise.all([this.#loadRows(), old && this.#loadStates(false)]);
  }

  async #loadHistory(have?: PathHistoryEntry[]): Promise<void> {
    const newest = this.#latestHistory.begin();
    const path = this.open;
    if (path === null) return;
    try {
      const { items, last } = await readPages({
        ask: (offset) => {
          if (!newest() || !this.#mayAsk()) throw POSTPONED;
          return explorerHistory({ pool: this.#id, path, offset });
        },
        items: (v) => v.entries,
        key: historyKey,
        want: this.#wantHistory,
        have,
      });
      if (!newest()) return;
      this.history = { ...last, entries: items };
      this.#wantHistory = Math.max(1, items.length);
      this.historyError = null;
      this.open = last.path; // as above
    } catch (e) {
      if (e !== POSTPONED && newest()) this.historyError = toApiError(e);
    }
  }
}
