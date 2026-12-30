// The restore of one pool. It runs in the daemon, not in the window: it may have been started before
// the tab was opened, and it goes on without it. The watch stream does not tell of it, so while one
// runs it is asked for every second.
import { ApiError, restoreCancel, restoreJob, restoreStart, toApiError } from './api';
import { CodeRestoreRunning, RestoreRunning, type RestoreJob, type RestoreRequest } from './gen/model';
import { ANSWER_TOO_LARGE } from './ipc';
import { Latest } from './latest';
import { connection } from './stores/connection.svelte';

export const POLL_MS = 1000;
/** Between tries that fail while no job is known to run. */
export const RETRY_MS = 10_000;

/** The result last dismissed in each pool: the daemon keeps it, but nobody wants to see it again. */
const dismissed = new Map<string, string>();

/** Whether this is the job that was asked for at the time since. */
export function isJobOf(job: RestoreJob, req: RestoreRequest, since: number): boolean {
  const what = (r: RestoreRequest) => JSON.stringify([r.paths, r.version ?? '', r.to ?? '', !!r.in_place, !!r.beside]);
  return Date.parse(job.started ?? '') >= since && what(job.request) === what(req);
}

/** The fields are for reading. */
export class PoolRestore {
  /** The one that runs, or the last one with its result; null: none, or dismissed. */
  job = $state.raw<RestoreJob | null>(null);
  /** The job that was seen running and that the daemon no longer knows: it was restarted, and nobody can say how the job ended. */
  lost = $state.raw<RestoreJob | null>(null);
  /** The daemon has the job, but its answer is too large to read. Nothing is asked any more. */
  tooLarge = $state(false);
  /** From the call of start() until its answer. */
  starting = $state(false);
  /** From the call of cancel() until the job has ended. */
  cancelling = $state(false);
  /** Why the last start() or cancel() failed. Gone once the job has ended, or if the one that was to be started is found after all. */
  error = $state.raw<ApiError | null>(null);

  #pool: string;
  #onEnd: () => void;
  #latest = new Latest();
  #timer: ReturnType<typeof setTimeout> | undefined;
  /** A question is due, but the window is hidden. */
  #waiting = false;
  /** The start that failed, maybe only in its answer. */
  #failed: { req: RestoreRequest; since: number } | null = null;
  #gone = false;

  /** onEnd: a job seen running has ended, so files may have changed. */
  constructor(pool: string, onEnd: () => void = () => {}) {
    this.#pool = pool;
    this.#onEnd = onEnd;
    document.addEventListener('visibilitychange', this.#onShow);
  }

  get running(): boolean {
    return this.job?.state === RestoreRunning;
  }

  /** Asks for the job, and goes on asking while one runs. */
  look = async (): Promise<void> => {
    if (this.#gone || this.starting) return; // the answer to start() says more
    clearTimeout(this.#timer);
    if (document.visibilityState === 'hidden') {
      this.#waiting = true;
      return;
    }
    this.#waiting = false;
    if (connection.state !== 'up') return this.#again();
    const newest = this.#latest.begin();
    try {
      const job = await restoreJob(this.#pool);
      if (newest()) this.#take(job);
    } catch (e) {
      if (!newest()) return;
      const { kind, code } = toApiError(e);
      if (code === ANSWER_TOO_LARGE) {
        this.#set(null);
        this.tooLarge = true;
      } else if (kind === 'not_found' || kind === 'usage') this.#set(null); // there is no such pool, nor will there be
      else this.#again();
    }
  };

  /** Whether it was started; if not, error says why. Does nothing while one is starting. */
  async start(req: RestoreRequest): Promise<boolean> {
    if (this.#gone || this.starting) return false;
    if (this.running) {
      this.error = new ApiError('conflict', '', CodeRestoreRunning);
      return false;
    }
    this.starting = true;
    this.#forget();
    const since = Date.now();
    clearTimeout(this.#timer);
    const newest = this.#latest.begin();
    try {
      const job = await restoreStart(req);
      this.starting = false;
      if (newest()) this.#take(job, true);
      return true;
    } catch (e) {
      this.starting = false;
      if (newest()) {
        this.error = toApiError(e);
        this.#failed = { req, since };
        await this.look(); // another one may run, or this one after all if only the answer was late
        return this.error === null;
      }
      return false;
    }
  }

  async cancel(): Promise<void> {
    if (this.#gone || !this.running || this.cancelling) return;
    this.cancelling = true;
    this.error = null;
    try {
      await restoreCancel(this.#pool); // it may take a moment to end: the questions go on
    } catch (e) {
      if (this.#gone) return;
      this.cancelling = false;
      this.error = toApiError(e);
    }
  }

  /** Puts the error away, and the result for as long as this window lives. */
  dismiss(): void {
    this.#forget();
    if (!this.job || this.running) return;
    dismissed.set(this.#pool, this.job.id);
    this.job = null;
  }

  destroy(): void {
    this.#gone = true;
    this.#latest.drop();
    clearTimeout(this.#timer);
    document.removeEventListener('visibilitychange', this.#onShow);
  }

  #forget(): void {
    this.error = null;
    this.#failed = null;
    this.lost = null;
    this.tooLarge = false;
  }

  #onShow = (): void => {
    if (this.#waiting && document.visibilityState !== 'hidden') void this.look();
  };

  #again(): void {
    clearTimeout(this.#timer);
    this.#timer = setTimeout(this.look, this.running ? POLL_MS : RETRY_MS);
  }

  /** started: it is new, so if it is over already it has just ended. */
  #take(job: RestoreJob, started = false): void {
    if (this.running && job.state === '') this.lost = this.job;
    if (this.#failed && isJobOf(job, this.#failed.req, this.#failed.since)) {
      this.error = null;
      this.#failed = null;
      started = true;
    }
    this.#set(job.state === '' || job.id === dismissed.get(this.#pool) ? null : job, started);
  }

  #set(job: RestoreJob | null, started = false): void {
    const ran = this.running || started;
    this.job = job;
    if (this.running) return this.#again();
    this.cancelling = false;
    if (!ran) return;
    this.error = null; // that one is running, or could not be cancelled
    this.#onEnd();
  }
}

export function _resetDismissedForTests(): void {
  dismissed.clear();
}
