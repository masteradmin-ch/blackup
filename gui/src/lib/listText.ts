// The words for where the explorer's list of earlier versions comes from, and what it lacks.
import { dayTime } from './explorerText';
import { ListBadAnswer, ListHubOld, ListNoHub, ListRefused, ListSlow, ListTooLarge, ListUnreachable, OriginHub, OriginNone, OriginOwn, type ListInfo, type PoolState } from './gen/model';
import { t } from './i18n/index.svelte';
import { shownName } from './shownName';

/** What the explorer knows, see there. */
interface Known { list: ListInfo | null; states: PoolState[]; asked: boolean }

export interface ListWords {
  /** '' if there is nothing wrong. */
  title: string;
  /** With {hub} where a link to the page "Hub and backup" goes, if that helps. */
  text: string;
  /** What is missing in the list besides, a sentence or two each. */
  gaps: string[];
}

/** No list yet, but the hub's first answer may bring one. */
export function listAwaited({ list, asked }: Known): boolean {
  return !list || (list.origin === OriginNone && !asked && list.problem !== ListNoHub);
}

const sentences = (...all: (string | false)[]) => all.filter(Boolean).join(' ');

/** has: there are states of a list from before. */
function problemWords(problem: string, has: boolean, when: string, noList: string): Omit<ListWords, 'gaps'> {
  const from = t('explorer.list.from', { when });
  const before = has && t('explorer.list.before', { when });
  const instead = !has && noList;
  switch (problem) {
    case ListNoHub: return { title: t('explorer.list.noHub'), text: t('explorer.list.noHubText') };
    case ListUnreachable:
    case ListSlow: return {
      title: t(problem === ListSlow ? 'explorer.list.slow' : 'explorer.list.unreachable'),
      text: has ? sentences(from, t('explorer.list.goOn')) : sentences(noList, t('explorer.list.never')),
    };
    case ListHubOld: return { title: t('explorer.list.hubOld'), text: sentences(t('explorer.list.hubOldText'), t('explorer.list.hubOldMore'), has ? from : noList) };
    case ListTooLarge: return { title: t(has ? 'explorer.list.tooLargeNew' : 'explorer.list.tooLarge'), text: sentences(before, instead, t('explorer.list.tooLargeText')) };
    case ListRefused: return { title: t(has ? 'explorer.list.refusedNew' : 'explorer.list.refused'), text: sentences(before, t('explorer.list.refusedText'), instead, t('explorer.list.refusedMore')) };
    case ListBadAnswer: return { title: t(has ? 'explorer.list.badAnswerNew' : 'explorer.list.badAnswer'), text: sentences(before, instead, t('explorer.list.badAnswerText')) };
    default: return { // of a newer daemon
      title: t(has ? 'explorer.list.failedNew' : 'explorer.list.failed'),
      text: sentences(before, t('explorer.list.failedText', { problem: shownName(problem) }), instead),
    };
  }
}

/**
 * null: there is nothing to say, or not yet. folderMissing: the pool's folder is not there; its error says that
 * versions are missing, and why. asking: the hub has been asked for the first time and takes long.
 */
export function listWords(q: Known, { folderMissing = false, asking = false } = {}): ListWords | null {
  const { list, states } = q;
  if (!list || listAwaited(q)) return null;
  const has = states.length > 0;
  // left_out alone also sets incomplete
  const incomplete = list.incomplete && (!list.left_out || !!list.other_gaps);
  const wayOut = { [OriginOwn]: t('explorer.list.gapsOwn'), [OriginHub]: t('explorer.list.gapsHub') }[list.origin] ?? '';
  const gaps: string[] = [];
  if (incomplete && !folderMissing) gaps.push(sentences(t('explorer.list.gaps'), wayOut));
  if (list.left_out) gaps.push(t('explorer.list.leftOut'));

  const unknown = incomplete && !folderMissing && list.origin === OriginHub;
  if (list.problem) {
    const noList = t(unknown ? 'explorer.list.unknownText' : 'explorer.list.noList');
    return { ...problemWords(list.problem, has, dayTime(list.as_of), noList), gaps };
  }
  if (!has) {
    const none = { title: t('explorer.list.none'), gaps };
    const each = t('explorer.list.eachBackup');
    if (unknown) return { ...none, text: t('explorer.list.unknownText') };
    // with gaps there may be a backup that is not listed
    if (list.origin !== OriginNone && incomplete) return { ...none, text: sentences(t('explorer.list.noneShown'), each) };
    if (list.origin === OriginNone && !list.reachable) return null; // the hub was not even asked, and an error says why
    return { ...none, text: sentences(t(list.origin === OriginNone ? 'explorer.list.noHubBackup' : 'explorer.list.noBackup'), each, t('explorer.list.more')) };
  }
  const text = asking && list.origin === OriginHub ? sentences(t('explorer.list.from', { when: dayTime(list.as_of) }), t('explorer.list.asking')) : '';
  if (gaps.length === 0 && !text) return null;
  return { title: gaps.length > 0 ? t('explorer.list.incomplete') : '', text, gaps };
}
