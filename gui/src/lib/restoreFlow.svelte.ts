// From the button to the restore: what would happen is asked first, then the person, where that is due.
// One thing at a time; the restore itself is in poolRestore.svelte.ts.
import { SvelteMap } from 'svelte/reactivity';
import { ApiError, listPools, restoreJob, restorePreview, restoreStart, toApiError } from './api';
import type { Explorer } from './explorer.svelte';
import { stampedName } from './explorerText';
import { CodeHubUnreachable, CodeInsidePool, CodeStateGone, type RestorePreview, type RestoreRequest } from './gen/model';
import { ipc } from './ipc';
import { Latest } from './latest';
import { isJobOf } from './poolRestore.svelte';
import type { Choice, Plan } from './restoreText';
import { canAct } from './stores/connection.svelte';

/** From this size on a copy is asked about. */
export const LARGE = 1e9;

/** Why nothing was started, unless PoolRestore has the error. */
export type Message =
  | { kind: 'nothing' | 'space'; plan: Plan }
  | { kind: 'inside'; choice: Choice }
  | { kind: 'error'; choice: Choice; error: ApiError };

interface Said { message: Message; at: number }

// A copy that is being asked for goes on when the person leaves the tab. What there is to say of it
// waits here for the next flow of the pool. All by the ID of the pool.
const present = new Map<string, RestoreFlow>();
const left = new SvelteMap<string, Choice>();
const kept = new Map<string, { question?: Plan; message?: Said }>();
export function _resetLeftForTests(): void {
  for (const m of [present, left, kept]) m.clear();
}

/** What is saved in one of these goes to other devices. */
async function poolFolders(): Promise<string[]> {
  return (await listPools()).map((p) => p.path).filter(Boolean);
}

/** Whether path is folder or lies in it. Both are absolute; symbolic links only the daemon sees through. */
export function isInside(path: string, folder: string): boolean {
  const bare = (p: string) => p.replace(/\/+$/, '');
  return `${bare(path)}/`.startsWith(`${bare(folder)}/`);
}

/** Create one with each Explorer, and destroy() both. The fields are for reading. */
export class RestoreFlow {
  /** What was chosen last, from the click until it runs, is asked about or is over. */
  asking = $state.raw<Choice | null>(null);
  /** Waits for the person's answer; stays until the daemon has taken the start. */
  question = $state.raw<Plan | null>(null);

  #said = $state.raw<Said | null>(null);
  #pool: string;
  #explorer: Explorer;
  #latest = new Latest();
  #gone = false;

  constructor(pool: string, explorer: Explorer) {
    this.#pool = pool;
    this.#explorer = explorer;
    this.question = kept.get(pool)?.question ?? null;
    this.#said = kept.get(pool)?.message ?? null;
    kept.delete(pool);
    present.set(pool, this);
  }

  /** Nothing can be started: something is under way, or there is no daemon to do it. */
  get off(): boolean {
    const { restore } = this.#explorer;
    return !canAct() || left.has(this.#pool) || this.asking !== null || this.question !== null || restore.starting || restore.running;
  }
  /** An error is over once a restore has ended after it: how that ended says more. */
  get message(): Message | null {
    if (!this.#said) return null;
    const { message, at } = this.#said;
    const { job, lost, tooLarge } = this.#explorer.restore;
    return message.kind === 'error' && (lost || tooLarge || Date.parse(job?.finished ?? '') >= at) ? null : message;
  }
  get starting(): boolean { return this.#explorer.restore.starting; }

  isAsking(c: Choice): boolean {
    const a = this.asking ?? left.get(this.#pool);
    return !!a && a.action === c.action && a.path === c.path && a.version === c.version && a.name === c.name;
  }

  async ask(c: Choice): Promise<void> {
    if (this.off) return;
    this.asking = c;
    const newest = this.#latest.begin();
    try {
      const plan = await this.#plan(c);
      if (!newest()) return;
      if (!plan) return;
      this.dismiss(); // what was said of the last one is not about this one
      await this.#go(plan);
    } catch (e) {
      if (newest()) this.#fail(c, toApiError(e));
    } finally {
      if (newest()) this.asking = null;
      if (this.#gone) left.delete(this.#pool);
    }
  }

  /** The answer is yes. */
  async confirm(): Promise<void> {
    if (!this.question || this.starting) return;
    await this.#start(this.question);
    this.question = null;
  }
  /** Not while it is starting: it would look as if nothing had been started. */
  cancel(): void {
    if (!this.starting) this.question = null;
  }
  /** The person went elsewhere: no question comes up about what is not shown any more. */
  leave(): void {
    if (this.asking?.action !== 'inPlace' || this.starting) return;
    this.#latest.drop();
    this.asking = null;
  }
  /** Puts away what is said, also of a restore that is over. */
  dismiss(): void {
    this.#said = null;
    this.#explorer.restore.dismiss();
  }
  /** A copy goes on; see kept. */
  destroy(): void {
    this.leave();
    this.#gone = true;
    if (this.asking) left.set(this.#pool, this.asking);
    if (present.get(this.#pool) === this) present.delete(this.#pool);
  }

  /** null: no folder was chosen. */
  async #plan(c: Choice): Promise<Plan | null> {
    const request: RestoreRequest = { pool: this.#pool, paths: [c.path], version: c.version };
    const plan = async (more: Partial<RestoreRequest>): Promise<Plan> => {
      const req = { ...request, ...more };
      return { choice: c, request: req, preview: await restorePreview(req) };
    };
    switch (c.action) {
      case 'inPlace': return plan({ in_place: true });
      case 'beside': return plan({ beside: true });
      case 'elsewhere': {
        const folder = await ipc.pickFolder();
        return folder ? this.#elsewhere(c, folder, plan) : null;
      }
      case 'pool': {
        const to = await this.#downloads(c);
        if (!to) return plan({});
        try {
          return await plan({ to, new_folder: true });
        } catch (e) {
          // the daemon sees through links: Downloads may lie in a pool after all
          if (toApiError(e).kind === 'usage') return plan({});
          throw e;
        }
      }
    }
  }

  /** Into a new folder there: the one that was chosen, like Documents, is hardly ever empty. */
  async #elsewhere(c: Choice, folder: string, plan: (more: Partial<RestoreRequest>) => Promise<Plan>): Promise<Plan | null> {
    const pools = await poolFolders().catch(() => []); // without them the daemon tells
    if (pools.some((p) => isInside(folder, p))) {
      this.#say({ kind: 'inside', choice: c });
      return null;
    }
    const name = (c.name || c.path).split('/').at(-1) || this.#explorer.pool;
    const to = await ipc.downloadTarget(stampedName(name, c.time), folder);
    if (!to) throw new ApiError('internal', `${folder}: no such folder`);
    return plan({ to, new_folder: true });
  }

  /** Where a copy of the whole pool goes. null is the restore folder: without a Downloads folder, or if that is part of a pool. */
  async #downloads(c: Choice): Promise<string | null> {
    try {
      const [to, pools] = await Promise.all([ipc.downloadTarget(stampedName(this.#explorer.pool, c.time)), poolFolders()]);
      return to && !pools.some((p) => isInside(to, p)) ? to : null;
    } catch {
      return null;
    }
  }

  async #go(plan: Plan): Promise<void> {
    const { choice, preview: v } = plan;
    if (doesNothing(plan)) this.#say({ kind: 'nothing', plan });
    else if (!v.reachable) this.#fail(choice, new ApiError('conflict', '', CodeHubUnreachable));
    else if (!v.fits) this.#say({ kind: 'space', plan });
    else if (choice.action === 'inPlace' || (choice.action !== 'elsewhere' && v.bytes >= LARGE)) this.#put(plan);
    else await this.#start(plan);
  }

  #put(plan: Plan): void {
    const flow = this.#gone ? present.get(this.#pool) : this;
    if (flow && !flow.#explorer.restore.running) flow.question = plan;
    else kept.set(this.#pool, { question: plan });
  }
  /** Instead of what was said before. */
  #say(message: Message): void {
    const flow = this.#gone ? present.get(this.#pool) : this;
    const said = { message, at: Date.now() };
    if (!flow) return void kept.set(this.#pool, { message: said });
    flow.dismiss();
    flow.#said = said;
  }

  async #start({ choice, request }: Plan): Promise<void> {
    if (this.#gone) {
      const since = Date.now();
      try {
        await restoreStart(request);
      } catch (e) {
        const job = await restoreJob(this.#pool).catch(() => null); // only the answer may have been late
        if (!job || !isJobOf(job, request, since)) return this.#fail(choice, toApiError(e));
      }
      const now = present.get(this.#pool);
      if (now) void now.#explorer.restore.look();
      return;
    }
    const { restore } = this.#explorer;
    if (await restore.start(request)) {
      // what is shown is what was; the result is in what is now
      if (choice.action === 'inPlace' && choice.folder && this.#explorer.at === choice.version) this.#explorer.now();
    } else if (restore.error?.code === CodeInsidePool) this.#fail(choice, restore.error);
    else if (restore.error) this.#readAgain(restore.error);
  }

  #fail(choice: Choice, error: ApiError): void {
    this.#say(error.code === CodeInsidePool ? { kind: 'inside', choice } : { kind: 'error', choice, error }); // seen through a link, or new
    this.#readAgain(error);
  }
  /** What was chosen is not there any more, so the lists are old. */
  #readAgain(e: ApiError): void {
    if (this.#gone) return;
    if (e.code === CodeStateGone || e.kind === 'not_found') void this.#explorer.refresh();
  }
}

function doesNothing({ choice, preview: v }: Plan): boolean {
  if (choice.action === 'beside') return v.name === '';
  return written(v) + v.dirs === 0;
}
const written = (v: RestorePreview): number => v.back + v.changed;
