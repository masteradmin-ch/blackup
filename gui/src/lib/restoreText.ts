// What is said before, during and after a restore. The daemon counts files and links together, and so
// do the sentences. Names and paths go through mark, see Phrase.
import { codeText, longTime } from './explorerText';
import {
  CodeDiskFull, RestoreCancelled, RestoreFailed, RestoreRunning, SkipBelow, SkipFolderThere, SkipInternal, SkipLinkOutside, SkipNoFolder,
  SkipNoPermission, SkipTooLong, SkipUnsupported, type RestoreJob, type RestorePreview, type RestoreRequest, type RestoreSummary, type SkippedEntry,
} from './gen/model';
import { formatBytes, formatDuration, t, type Key, type PluralKey } from './i18n/index.svelte';
import { shownName, shownText } from './shownName';

export type Sentence = (mark: (name: string) => string) => string;

/** What the person chose: which version of what, and what is to happen with it. */
export interface Choice {
  /** Back to its place; a copy next to it; a copy in a folder of choice; a copy of the whole pool in Downloads. */
  action: 'inPlace' | 'beside' | 'elsewhere' | 'pool';
  /** '' is the whole pool. */
  path: string;
  /** For the other version from a conflict: its own path, to which it comes back. Else ''. */
  name: string;
  folder: boolean;
  link: boolean;
  version: string;
  time: string;
  /** The time in words, for within a sentence. */
  when: string;
}
/** What is about to happen. */
export interface Plan {
  choice: Choice;
  request: RestoreRequest;
  preview: RestorePreview;
}
export interface Question {
  title: Sentence;
  confirm: string;
  /** What happens. */
  lines: Sentence[];
  /** Where. '' for a copy, whose lines say it. */
  reach: string;
  /** What else should be known. */
  notes: Sentence[];
}

/** Where to find what a reset replaces. */
const where = (count: number, link: boolean): Sentence[] => counted(link ? 'explorer.restore.where.link' : 'explorer.restore.where.file', count);
const say = (key: Key | PluralKey, params?: Record<string, string | number>): Sentence => () => t(key, params);
const counted = (key: PluralKey, count: number): Sentence[] => (count > 0 ? [say(key, { count })] : []);
/** In quotation marks: a name can read like a part of the sentence. */
export const quoted = (mark: (name: string) => string, name: string): string => t('explorer.quoted', { name: mark(shownName(name)) });
const named = (key: Key | PluralKey, name: string): Sentence => (mark) => t(key, { name: quoted(mark, name) });
const placed = (key: Key | PluralKey, place: string, params?: Record<string, string | number>): Sentence =>
  (mark) => t(key, { ...params, place: quoted(mark, place) });

export function questionOf(plan: Plan, pool: string): Question {
  return plan.choice.action === 'inPlace' ? resetQuestion(plan, pool) : copyQuestion(plan, pool);
}

function resetQuestion({ choice: c, preview: v }: Plan, pool: string): Question {
  // As the result will say it, which does not know what else is there.
  const comesBack = v.changed + v.unchanged === 0;
  const title = `explorer.restore.title.${comesBack ? 'back' : 'reset'}${c.path ? '' : 'Pool'}` as Key;
  const lines: Sentence[] = [];
  if (c.folder) {
    lines.push(
      say('explorer.restore.state', { when: c.when }),
      ...(v.back + v.changed === 0 ? [say('explorer.restore.onlyDirs')] : []),
      ...counted('explorer.restore.back', v.back),
      ...counted('explorer.restore.changed', v.changed),
    );
  } else {
    if (c.name) lines.push((mark) => t('explorer.restore.file.other', { path: quoted(mark, c.path) }));
    lines.push(say(`explorer.restore.${c.link ? 'link' : 'file'}.${v.changed > 0 ? 'reset' : 'back'}`, { when: c.when }));
  }
  lines.push(
    ...counted('explorer.restore.dirs', v.dirs),
    ...counted('explorer.restore.unchanged', v.unchanged),
    ...counted('explorer.restore.stay', v.stay),
  );
  const notes: Sentence[] = [];
  if (v.changed > 0) {
    notes.push(v.keep_versions_s > 0
      ? say('explorer.restore.keep', { time: formatDuration(v.keep_versions_s, 'long') })
      : say('explorer.restore.keepOpen'), ...where(v.changed, c.link));
  }
  if (c.folder) notes.push(...counted('explorer.restore.newer', v.newer_kept));
  // during a pause no pool is in sync, and the pause says more
  if (v.paused) notes.push(say('explorer.restore.paused'));
  else if (!v.in_sync) notes.push(say('explorer.restore.notInSync'));
  if (v.conflicts > 0) notes.push(say('explorer.restore.conflicts'));
  return {
    title: named(title, c.name || c.path || pool), lines, notes, reach: t('explorer.restore.everywhere'),
    confirm: t(comesBack ? 'explorer.restore.button.back' : 'explorer.restore.button.reset'),
  };
}

function copyQuestion({ choice: c, request, preview: v }: Plan, pool: string): Question {
  const size = formatBytes(v.bytes);
  const beside = c.action === 'beside';
  return {
    title: named(beside ? 'explorer.restore.title.copy' : 'explorer.restore.title.copyPool', c.name || c.path || pool),
    confirm: t('explorer.restore.button.copy'),
    reach: '',
    lines: beside
      ? [say('explorer.restore.copy.synced', { size }), named('explorer.restore.copy.name', v.name)]
      : [say('explorer.restore.copy.local', { size }), request.to ? placed('explorer.restore.copy.place', request.to) : say('explorer.restore.copy.default')],
    notes: beside && v.paused ? [say('explorer.restore.paused')] : [],
  };
}

/** Why there is no question: nothing would happen. */
export function nothingOf({ choice: c, preview: v }: Plan): Sentence[] {
  if (c.action !== 'inPlace') return [say('explorer.restore.nothing.copy')];
  const stay = counted('explorer.restore.stay', v.stay);
  if (v.refused === 0) return [say(`explorer.restore.nothing.${c.folder ? 'dir' : c.link ? 'link' : 'file'}`), ...stay];
  if (v.unchanged === 0) return [say('explorer.restore.nothing.refused'), ...stay];
  return [say('explorer.restore.nothing.rest'), ...counted('explorer.restore.unchanged', v.unchanged), ...counted('explorer.restore.refused', v.refused), ...stay];
}

const REASONS: Record<string, Key> = {
  [SkipLinkOutside]: 'explorer.restore.reason.link_outside', [SkipFolderThere]: 'explorer.restore.reason.folder_there',
  [SkipNoFolder]: 'explorer.restore.reason.no_folder', [SkipBelow]: 'explorer.restore.reason.below_other',
  [SkipNoPermission]: 'explorer.restore.reason.no_permission', [SkipUnsupported]: 'explorer.restore.reason.unsupported',
  [SkipTooLong]: 'explorer.restore.reason.too_long', [SkipInternal]: 'explorer.restore.reason.internal', [CodeDiskFull]: 'explorer.restore.reason.disk_full',
};

/** Which entries are left out, and why. lines is what a daemon without entries has. */
export function reasonsOf(entries: SkippedEntry[] | undefined, lines: string[]): Sentence[] {
  if (!entries) return lines.map((line) => (mark) => t('explorer.restore.failed.other', { error: mark(shownText(line)) }));
  return entries.map(({ path, code, text }) => {
    const own = Object.hasOwn(REASONS, code) ? REASONS[code] : undefined;
    return own ? named(own, path) : (mark) => t('explorer.restore.reason.other', { name: quoted(mark, path), text: mark(shownText(text)) });
  });
}

export interface Report {
  title: Sentence;
  lines: Sentence[];
}

/** pool: its name, for a restore of all of it. */
export function reportOf(j: RestoreJob, pool: string): Report {
  const { title, lines } = whatHappened(j, pool);
  if (j.state === RestoreRunning || !(new Date(j.finished ?? '').getUTCFullYear() > 1)) return { title, lines };
  const ended = j.state === RestoreFailed || j.state === RestoreCancelled ? 'explorer.restore.ended' : 'explorer.restore.finished';
  return { title, lines: [...lines, say(ended, { when: longTime(j.finished) })] };
}

function whatHappened(j: RestoreJob, pool: string): Report {
  switch (j.state) {
    case RestoreRunning: return { title: titleOf('run', j, pool), lines: [say('explorer.restore.run.files', { count: j.files })] };
    case RestoreFailed: return { title: titleOf('failed', j, pool), lines: [reason(j), ...remains(j)] };
    case RestoreCancelled: return { title: titleOf('cancelled', j, pool), lines: remains(j) };
    default: return j.summary ? done(j, j.summary, pool) : { title: about('explorer.restore.done.other', j, pool), lines: [] };
  }
}

/** Of a job that ended with the daemon. */
export function lostReport(j: RestoreJob, pool: string): Report {
  return { title: titleOf('lost', j, pool), lines: [say('explorer.restore.lost.text')] };
}

function reason(j: RestoreJob): Sentence {
  const own = codeText({ code: j.error_code });
  return own ? say('explorer.restore.failed.reason', { error: own }) : (mark) => t('explorer.restore.failed.other', { error: mark(shownText(j.error ?? '')) });
}

/** What a job is about; '' for several files. */
function subject(j: RestoreJob, pool: string): string {
  if (j.name) return j.name; // the version of a conflict copy, which leaves the file asked for as it is
  const [path = '', ...more] = j.request.paths;
  if (more.length > 0) return ''; // only the command line does that
  return path === '' || path === '.' ? pool || j.pool : path;
}

const about = (key: Key, j: RestoreJob, pool: string): Sentence => {
  const name = subject(j, pool);
  return name ? named(key, name) : say(key, { name: t('explorer.restore.several') });
};

function titleOf(state: 'run' | 'failed' | 'cancelled' | 'lost', j: RestoreJob, pool: string): Sentence {
  return about(`explorer.restore.${state}.${j.request.in_place ? 'inPlace' : 'copy'}`, j, pool);
}

const skipped = (s: RestoreSummary): Sentence[] => counted('explorer.restore.done.skipped', Math.max(s.skipped.length, s.skipped_total ?? 0));

function done(j: RestoreJob, s: RestoreSummary, pool: string): Report {
  const written = s.files + s.links;
  const end = [...skipped(s), ...(s.pool_folder_missing ? [say('explorer.restore.done.folderMissing')] : [])];
  if (j.request.in_place) {
    if (written === 0) {
      const same = counted('explorer.restore.done.unchanged', s.unchanged);
      // what cannot be written is left out, and the restore goes on to its end
      if (skipped(s).length > 0) return { title: about('explorer.restore.done.notRestored', j, pool), lines: [say('explorer.restore.left.noFile'), ...same, ...end] };
      const dirs = s.dirs > 0 ? [say('explorer.restore.done.dirs')] : []; // it counts those that were there, too
      return { title: about('explorer.restore.done.other', j, pool), lines: [say('explorer.restore.done.noFile'), ...dirs, ...same, ...end] };
    }
    const links = s.files === 0;
    return {
      title: about(s.replaced + s.unchanged === 0 ? 'explorer.restore.done.back' : 'explorer.restore.done.reset', j, pool),
      lines: [
        ...counted(links ? 'explorer.restore.done.links' : 'explorer.restore.done.files', written - s.replaced),
        ...counted(links ? 'explorer.restore.done.linksChanged' : 'explorer.restore.done.changed', s.replaced),
        ...where(s.replaced, links),
        ...counted('explorer.restore.done.unchanged', s.unchanged),
        ...end,
      ],
    };
  }
  if (!s.target || written + s.dirs === 0) return { title: about('explorer.restore.done.noCopy', j, pool), lines: end };
  const size = written === 0 ? say('explorer.restore.done.onlyDirs') : s.files === 0 ? say('explorer.restore.links', { count: s.links }) : say('explorer.restore.size', { files: t('versions.files', { count: written }), size: formatBytes(s.bytes) });
  if (j.request.beside) return { title: named('explorer.restore.done.beside', s.target.split('/').at(-1)!), lines: [size, say('explorer.restore.done.synced'), ...end] };
  const [path = '', ...more] = j.request.paths;
  const there = more.length > 0 || path === '' || path === '.' ? [] : [named('explorer.restore.done.as', j.name || path)];
  return { title: placed('explorer.restore.done.to', s.target), lines: [size, ...there, ...end] };
}

/** What a restore that broke off has changed, and what not. */
function remains({ request, summary: s }: RestoreJob): Sentence[] {
  const written = s ? s.files + s.links : 0;
  const end = s ? skipped(s) : [];
  if (request.in_place) {
    if (written > 0) return [say('explorer.restore.left.files', { count: written }), ...end];
    return [say('explorer.restore.left.noFile'), ...(s && s.dirs > 0 ? [say('explorer.restore.left.dirs')] : []), ...end];
  }
  if (!request.beside && written === 0 && s?.target && s.dirs > 0) return [placed('explorer.restore.left.emptyDirs', s.target), ...end];
  if (request.beside || written === 0) return [say('explorer.restore.left.noCopy'), ...end];
  return [placed('explorer.restore.left.partCopy', s!.target, { count: written }), ...end];
}
