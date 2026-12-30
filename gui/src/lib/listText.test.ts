import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ListInfo, PoolState } from './gen/model';
import { currentLanguage, setLanguage } from './i18n/index.svelte';
import { listAwaited, listWords } from './listText';

const at = new Date(2026, 11, 28, 18, 45).toISOString();
const states: PoolState[] = [{ id: 'backup:1', time: at }];
const list = (over: Partial<ListInfo> = {}): ListInfo => ({ origin: 'hub', as_of: at, reachable: true, incomplete: false, ...over });
/** Without any list yet. */
const none = (over: Partial<ListInfo> = {}): ListInfo => ({ origin: 'none', reachable: true, incomplete: false, ...over });
const words = (l: ListInfo, s = states, more: { folderMissing?: boolean; asking?: boolean } = {}) => {
  const w = listWords({ list: l, states: s, asked: true }, more);
  const link = currentLanguage() === 'de' ? '[Hub und Backup]' : '[Hub & backup]';
  return w && [w.title, w.text.replace('{hub}', link), ...w.gaps].filter(Boolean).join(' | ').replaceAll('\u202f', ' ');
};

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(2026, 11, 30, 14, 10) });
});
afterEach(() => {
  setLanguage('en', '');
  vi.useRealTimers();
});

describe('what a list lacks', () => {
  it('a full and current one needs no words', () => {
    expect(words(list())).toBeNull();
    expect(words(list({ origin: 'own' }))).toBeNull();
  });

  it.each<[string, ListInfo, PoolState[], string, string]>([
    ['unreachable, with a list', list({ reachable: false, problem: 'unreachable' }), states,
      'The hub cannot be reached | The list is from Dec 28, 6:45 PM. You can go on browsing and searching. For now only what is on this device can be brought back.',
      'Der Hub ist nicht erreichbar | Stand der Liste: 28. Dez., 18:45. Ansehen und suchen geht weiter. Zurückholen kannst du im Moment nur, was auf diesem Gerät liegt.'],
    ['unreachable, without', none({ reachable: false, problem: 'unreachable' }), [],
      'The hub cannot be reached | Without its list only files known here are shown, no earlier states. If it never answers, check “[Hub & backup]”.',
      'Der Hub ist nicht erreichbar | Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände. Antwortet er nie, prüfe «[Hub und Backup]».'],
    ['slow, with a list', list({ reachable: false, problem: 'slow' }), states,
      'The hub took too long to answer | The list is from Dec 28, 6:45 PM. You can go on browsing and searching. For now only what is on this device can be brought back.',
      'Der Hub hat zu lange nicht geantwortet | Stand der Liste: 28. Dez., 18:45. Ansehen und suchen geht weiter. Zurückholen kannst du im Moment nur, was auf diesem Gerät liegt.'],
    ['slow, without', none({ reachable: false, problem: 'slow' }), [],
      'The hub took too long to answer | Without its list only files known here are shown, no earlier states. If it never answers, check “[Hub & backup]”.',
      'Der Hub hat zu lange nicht geantwortet | Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände. Antwortet er nie, prüfe «[Hub und Backup]».'],
    ['no hub', none({ reachable: false, problem: 'no-hub' }), [],
      'No hub is set up | You only see earlier versions kept on this device. For whole earlier states, set up a hub under “[Hub & backup]”.',
      'Es ist kein Hub eingerichtet | Du siehst nur frühere Versionen auf diesem Gerät. Für ganze frühere Stände richte unter «[Hub und Backup]» einen Hub ein.'],
    ['old hub, with a list', list({ problem: 'hub-old' }), states,
      'The hub runs an older blackup | Update the hub to see older versions. How to update it is under “[Hub & backup]”. The list is from Dec 28, 6:45 PM.',
      'Auf dem Hub läuft ein älteres blackup | Aktualisiere den Hub, um ältere Versionen zu sehen. Wie das geht, steht unter «[Hub und Backup]». Stand der Liste: 28. Dez., 18:45.'],
    ['old hub, without', none({ problem: 'hub-old' }), [],
      'The hub runs an older blackup | Update the hub to see older versions. How to update it is under “[Hub & backup]”. Without its list only files known here are shown, no earlier states.',
      'Auf dem Hub läuft ein älteres blackup | Aktualisiere den Hub, um ältere Versionen zu sehen. Wie das geht, steht unter «[Hub und Backup]». Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände.'],
    ['too-large, with a list', list({ problem: 'too-large' }), states,
      'The hub’s new list is too large to fetch | You see the one from Dec 28, 6:45 PM. For a single file there is the command “blackup pool versions <pool> <file>”.',
      'Die neue Liste des Hubs ist zu gross, um sie zu holen | Du siehst die bisherige, Stand: 28. Dez., 18:45. Für eine einzelne Datei gibt es den Befehl «blackup pool versions <Pool> <Datei>».'],
    ['too-large, without', none({ problem: 'too-large' }), [],
      'The hub’s list is too large | Without its list only files known here are shown, no earlier states. For a single file there is the command “blackup pool versions <pool> <file>”.',
      'Die Liste des Hubs ist zu gross | Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände. Für eine einzelne Datei gibt es den Befehl «blackup pool versions <Pool> <Datei>».'],
    ['bad-answer, with a list', list({ problem: 'bad-answer' }), states,
      'The hub’s new list cannot be read | You see the one from Dec 28, 6:45 PM. Update blackup on this device and on the hub.',
      'Die neue Liste des Hubs ist nicht lesbar | Du siehst die bisherige, Stand: 28. Dez., 18:45. Aktualisiere blackup auf diesem Gerät und auf dem Hub.'],
    ['bad-answer, without', none({ problem: 'bad-answer' }), [],
      'The hub’s list cannot be read | Without its list only files known here are shown, no earlier states. Update blackup on this device and on the hub.',
      'Die Liste des Hubs ist nicht lesbar | Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände. Aktualisiere blackup auf diesem Gerät und auf dem Hub.'],
    ['moon, with a list', list({ problem: 'moon' }), states,
      'The hub’s new list could not be fetched | You see the one from Dec 28, 6:45 PM. blackup reports: moon.',
      'Die neue Liste des Hubs liess sich nicht holen | Du siehst die bisherige, Stand: 28. Dez., 18:45. blackup meldet: moon.'],
    ['moon, without', none({ problem: 'moon' }), [],
      'The hub’s list could not be fetched | blackup reports: moon. Without its list only files known here are shown, no earlier states.',
      'Die Liste des Hubs liess sich nicht holen | blackup meldet: moon. Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände.'],
    ['refused, with a list', list({ problem: 'refused' }), states,
      'The hub did not send its new list | You see the one from Dec 28, 6:45 PM. It may be busy, then blackup asks again by itself. If this stays, check under “[Hub & backup]” whether the hub has this pool.',
      'Der Hub hat seine neue Liste nicht geschickt | Du siehst die bisherige, Stand: 28. Dez., 18:45. Vielleicht ist er beschäftigt, dann fragt blackup von selbst wieder. Bleibt es so, prüfe unter «[Hub und Backup]», ob der Hub diesen Pool hat.'],
    ['refused, without', none({ problem: 'refused' }), [],
      'The hub did not send its list | It may be busy, then blackup asks again by itself. Without its list only files known here are shown, no earlier states. If this stays, check under “[Hub & backup]” whether the hub has this pool.',
      'Der Hub hat seine Liste nicht geschickt | Vielleicht ist er beschäftigt, dann fragt blackup von selbst wieder. Ohne seine Liste siehst du nur hier bekannte Dateien, keine früheren Stände. Bleibt es so, prüfe unter «[Hub und Backup]», ob der Hub diesen Pool hat.'],
    ['a problem, and backups whose contents are not known', list({ reachable: false, problem: 'unreachable', as_of: undefined, incomplete: true }), [],
      'The hub cannot be reached | It is not known yet what the backups of this pool contain. If it never answers, check “[Hub & backup]”. | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on the hub.',
      'Der Hub ist nicht erreichbar | Noch ist nicht bekannt, was die Backups dieses Pools enthalten. Antwortet er nie, prüfe «[Hub und Backup]». | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf dem Hub «blackup backup reindex» für diesen Pool aus.'],
    ['no backup on the hub', none(), [],
      'No earlier states yet | The hub has no backup of this pool yet. Each backup adds a state that you can look at. More under “[Hub & backup]”.',
      'Noch keine früheren Stände | Der Hub hat noch kein Backup dieses Pools. Jedes Backup bringt einen Stand, den du ansehen kannst. Mehr unter «[Hub und Backup]».'],
    ['no backup on the hub, and something here cannot be read', none({ incomplete: true }), [],
      'No earlier states yet | The hub has no backup of this pool yet. Each backup adds a state that you can look at. More under “[Hub & backup]”. | Some earlier versions may be missing in this list. Right after an update or a restart this is normal.',
      'Noch keine früheren Stände | Der Hub hat noch kein Backup dieses Pools. Jedes Backup bringt einen Stand, den du ansehen kannst. Mehr unter «[Hub und Backup]». | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal.'],
    ['no own backup', list({ origin: 'own', as_of: undefined }), [],
      'No earlier states yet | There is no backup of this pool yet. Each backup adds a state that you can look at. More under “[Hub & backup]”.',
      'Noch keine früheren Stände | Es gibt noch kein Backup dieses Pools. Jedes Backup bringt einen Stand, den du ansehen kannst. Mehr unter «[Hub und Backup]».'],
    ['no states of the own backup, perhaps with gaps', list({ origin: 'own', as_of: undefined, incomplete: true }), [],
      'No earlier states yet | No backup of this pool can be shown yet. Each backup adds a state that you can look at. | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on this device.',
      'Noch keine früheren Stände | Noch lässt sich kein Backup dieses Pools zeigen. Jedes Backup bringt einen Stand, den du ansehen kannst. | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf diesem Gerät «blackup backup reindex» für diesen Pool aus.'],
    ['contents of the hub’s backups not known', list({ as_of: undefined, incomplete: true }), [],
      'No earlier states yet | It is not known yet what the backups of this pool contain. | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on the hub.',
      'Noch keine früheren Stände | Noch ist nicht bekannt, was die Backups dieses Pools enthalten. | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf dem Hub «blackup backup reindex» für diesen Pool aus.'],
    ['incomplete, from the hub', list({ incomplete: true }), states,
      'This list is not complete | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on the hub.',
      'Diese Liste ist nicht vollständig | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf dem Hub «blackup backup reindex» für diesen Pool aus.'],
    ['incomplete, own', list({ origin: 'own', incomplete: true }), states,
      'This list is not complete | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on this device.',
      'Diese Liste ist nicht vollständig | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf diesem Gerät «blackup backup reindex» für diesen Pool aus.'],
    ['left out', list({ incomplete: true, left_out: true }), states,
      'This list is not complete | Some entries are not in this list because their path is too long. The backup has them.',
      'Diese Liste ist nicht vollständig | Einige Einträge fehlen in dieser Liste, weil ihr Pfad zu lang ist. Im Backup sind sie.'],
    ['both', list({ incomplete: true, left_out: true, other_gaps: true }), states,
      'This list is not complete | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on the hub. | Some entries are not in this list because their path is too long. The backup has them.',
      'Diese Liste ist nicht vollständig | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf dem Hub «blackup backup reindex» für diesen Pool aus. | Einige Einträge fehlen in dieser Liste, weil ihr Pfad zu lang ist. Im Backup sind sie.'],
    ['both, without the hub', list({ reachable: false, problem: 'unreachable', incomplete: true, left_out: true, other_gaps: true }), states,
      'The hub cannot be reached | The list is from Dec 28, 6:45 PM. You can go on browsing and searching. For now only what is on this device can be brought back. | Some earlier versions may be missing in this list. Right after an update or a restart this is normal. If it stays, run “blackup backup reindex” for this pool on the hub. | Some entries are not in this list because their path is too long. The backup has them.',
      'Der Hub ist nicht erreichbar | Stand der Liste: 28. Dez., 18:45. Ansehen und suchen geht weiter. Zurückholen kannst du im Moment nur, was auf diesem Gerät liegt. | In dieser Liste können frühere Versionen fehlen. Kurz nach einem Update oder Neustart ist das normal. Bleibt es so, führe auf dem Hub «blackup backup reindex» für diesen Pool aus. | Einige Einträge fehlen in dieser Liste, weil ihr Pfad zu lang ist. Im Backup sind sie.'],
  ])('%s', (_, l, s, en, de) => {
    expect(words(l, s)).toBe(en);
    setLanguage('de', '');
    expect(words(l, s)).toBe(de);
  });
});

describe('while the folder of the pool is not there', () => {
  const gone = { folderMissing: true };
  it('only the sentence on gaps goes: the error says why', () => {
    expect(words(list({ incomplete: true }), states, gone)).toBeNull();
    expect(words(list({ incomplete: true, left_out: true, other_gaps: true }), states, gone))
      .toBe('This list is not complete | Some entries are not in this list because their path is too long. The backup has them.');
    expect(words(list({ incomplete: true, problem: 'unreachable', reachable: false }), states, gone)).toMatch(/^The hub cannot be reached \| The list is from [^|]*$/);
  });
  it('nothing is claimed of backups that have no states', () => {
    for (const origin of ['own', 'hub']) {
      expect(words(list({ origin, as_of: undefined, incomplete: true }), [], gone)).toBe('No earlier states yet | No backup of this pool can be shown yet. Each backup adds a state that you can look at.');
    }
  });
});

it('while the hub takes long to answer the first time, it says how old the list is', () => {
  const asking = { asking: true };
  expect(words(list({ reachable: false }), states, asking)).toBe('The list is from Dec 28, 6:45 PM. The hub is being asked for a newer one.');
  expect(words(list({ reachable: false, incomplete: true }), states, asking)).toMatch(/^This list is not complete \| The list is from .* newer one\. \| Some earlier/);
  expect(words(list({ problem: 'unreachable', reachable: false }), states, asking)).not.toContain('asked');
  expect(words(list({ origin: 'own' }), states, asking)).toBeNull();
});

describe('before the first answer', () => {
  const q = (l: ListInfo | null, asked = false) => ({ list: l, states: [], asked });
  it('no list only means: not yet', () => {
    expect(listAwaited(q(null))).toBe(true);
    expect(listAwaited(q(none({ reachable: false })))).toBe(true);
    expect(listWords(q(none({ reachable: false })))).toBeNull();
    expect(listAwaited(q(none(), true))).toBe(false);
  });
  it('nothing is said of the hub if the daemon could not ask it: an error says why', () => {
    expect(listWords(q(none({ reachable: false }), true))).toBeNull();
  });
  it('that no hub is set up is known at once', () => {
    expect(listAwaited(q(none({ reachable: false, problem: 'no-hub' })))).toBe(false);
    expect(listWords(q(none({ reachable: false, problem: 'no-hub' })))?.title).toBe('No hub is set up');
  });
  it('a list from before is used without a word', () => {
    expect(listWords({ list: list({ reachable: false }), states, asked: false })).toBeNull();
  });
});
