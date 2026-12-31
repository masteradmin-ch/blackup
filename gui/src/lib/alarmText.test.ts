import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { alarmFolder, alarmText, alarmTitle, targetText } from './alarmText';
import { AlarmCodes, TargetNoTopic, TargetNotSetUp, type AlarmCode, type AlarmView } from './gen/model';
import { formatDate, setLanguage } from './i18n/index.svelte';

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-31T12:00:00') });
  setLanguage('en', '');
});
afterEach(() => { vi.useRealTimers(); });

const since = '2026-12-30T15:01:09Z';
const a = (over: Partial<AlarmView>): AlarmView => ({
  id: 'a1', key: 'backup:p1:failing', severity: 'alarm', title: 'Backup of docs is failing', text: 'borg: connection closed',
  raised: '2026-12-30T21:02:00Z', ...over,
});
const inBoth = (f: () => string) => ['en', 'de'].map((l) => {
  setLanguage(l, '');
  return f();
});

/** Every code the daemon knows, with the title in both languages. A new code does not compile here, and fails below. */
const TITLES: Record<AlarmCode, [string, string]> = {
  'alarm-log': ['The alarm log cannot be used', 'Das Protokoll der Meldungen kann nicht benutzt werden'],
  'alarm-log-read': ['The alarm log could not be read; earlier alarms are not shown', 'Das Protokoll der Meldungen war nicht lesbar; frühere Meldungen fehlen'],
  'backup-config': ['Backups are off: the backup settings file is invalid', 'Backups sind aus: Die Datei mit den Backup-Einstellungen ist ungültig'],
  'backup-config-error': ['Backup of docs has a configuration error', 'Das Backup von docs hat einen Fehler in der Konfiguration'],
  'backup-failing': ['Backup of docs is failing', 'Das Backup von docs schlägt fehl'],
  'backup-status-file': ['Backup of docs is stopped: its status file cannot be read or written', 'Das Backup von docs steht still: Seine Statusdatei kann nicht gelesen oder geschrieben werden'],
  'backup-suspicious': ['Backup of docs needs a look', 'Beim Backup von docs bitte nachsehen'],
  'device-stale': ['laptop has not been seen for over 14 days', 'laptop hat sich schon länger als 14 Tage nicht gemeldet'],
  'disk-low': ['Low disk space on laptop', 'Wenig Speicherplatz auf laptop'],
  'ignored-kept': ['Files of docs that are not synced were kept', 'Nicht synchronisierte Dateien von docs wurden aufbewahrt'],
  'notify-config': ['Notifications are off: the notification settings file is invalid', 'Meldungen werden nicht verschickt: Die Datei mit ihren Einstellungen ist ungültig'],
  'pause-stuck': ['Syncing on laptop has not started again after a pause', 'Die Synchronisation auf laptop ist nach einer Pause nicht wieder angelaufen'],
  'paused-long': ['Syncing on laptop has been paused for over 24 hours', 'Die Synchronisation auf laptop ist seit über 24 Stunden pausiert'],
};
const ARGS: Record<string, string> = {
  pool: 'docs', device: 'laptop', duration: '1209600', path: 'House', more: '0',
  until: '2027-01-07T12:00:00Z', folder: '/home/u/docs/.stversions/.blackup-ignored/20261231-120000',
};
const coded = (code: string, args: Record<string, string> = {}, over: Partial<AlarmView> = {}) => {
  const names: readonly string[] = Object.hasOwn(AlarmCodes, code) ? AlarmCodes[code as AlarmCode] : [];
  return a({ key: 'k', title: 'DAEMON TITLE', text: 'daemon text', code, args: { ...Object.fromEntries(names.map((n) => [n, ARGS[n]!])), ...args }, ...over });
};

describe('alarmTitle', () => {
  it.each(Object.keys(AlarmCodes) as AlarmCode[])('%s has its words in both languages', (code) => {
    expect(inBoth(() => alarmTitle(coded(code)))).toEqual(TITLES[code]);
  });

  it.each(Object.keys(AlarmCodes) as AlarmCode[])('%s of the hub: the same words, but for the disk those of the hub', (code) => {
    const words = code === 'disk-low' ? ['Low disk space on the hub', 'Wenig Speicherplatz auf dem Hub'] : TITLES[code];
    expect(inBoth(() => alarmTitle(coded(code, {}, { on_hub: true })))).toEqual(words);
  });

  it('without the name of the device', () => {
    const titles = (code: string) => [{ device: '' }, undefined].flatMap((args) => inBoth(() => alarmTitle({ ...coded(code), args })));
    expect(titles('disk-low')).toEqual(['Low disk space', 'Wenig Speicherplatz', 'Low disk space', 'Wenig Speicherplatz']);
    expect(titles('paused-long').slice(2)).toEqual(['Syncing has been paused for over 24 hours', 'Die Synchronisation ist seit über 24 Stunden pausiert']);
    expect(titles('pause-stuck').slice(2)).toEqual(['Syncing has not started again after a pause', 'Die Synchronisation ist nach einer Pause nicht wieder angelaufen']);
  });

  it('says the limit in words', () => {
    const of = (duration: string) => inBoth(() => alarmTitle(coded('device-stale', { duration })));
    expect(of('86400')).toEqual(['laptop has not been seen for over 1 day', 'laptop hat sich schon länger als 1 Tag nicht gemeldet']);
    expect(of('3600')[1]).toBe('laptop hat sich schon länger als 1 Stunde nicht gemeldet');
  });

  it('is the daemon\'s without a code, with one of a newer daemon, and if something is missing', () => {
    setLanguage('de', '');
    for (const x of [
      a({ title: 'DAEMON TITLE' }), coded('moon'), coded('constructor'), coded('backup-failing', { pool: '' }), { ...coded('backup-failing'), args: undefined },
      coded('device-stale', { device: '' }), coded('device-stale', { duration: 'long' }), coded('device-stale', { duration: '0' }),
    ]) expect(alarmTitle(x)).toBe('DAEMON TITLE');
  });

  it('shows what cannot be seen in a name', () => {
    expect(alarmTitle(coded('backup-failing', { pool: 'do\u202Ecs{device}$&' }))).toBe('Backup of do<U+202E>cs{device}$& is failing');
  });

  it('a readable text for an alarm without a title, never its key', () => {
    expect(alarmTitle(a({ key: 'quota:future', title: 'Quota reached' }))).toBe('Quota reached');
    expect(alarmTitle(a({ key: 'quota:future', title: ' ' }))).toBe('Something needs you');
  });
});

// G13: the start of an alarm's problem comes as a field and is shown in local time.
describe('alarmText', () => {
  it('puts the start before the text, formatted for the reader', () => {
    expect(alarmText(a({ since }))).toBe(`Problem since ${formatDate(since)}: borg: connection closed`);
    expect(alarmText(a({ since, text: '' }))).toBe(`Problem since ${formatDate(since)}`);
    setLanguage('de', '');
    expect(alarmText(a({ since }))).toBe(`Problem seit ${formatDate(since)}: borg: connection closed`);
  });

  it('says when a device was last seen for the "not seen" hint, without its age text', () => {
    const hint = a({ key: 'stale:LAP', severity: 'hint', title: 'lap has not been seen for over 14 days', text: 'last seen 15 days ago', since });
    expect(alarmText(hint)).toBe(`Last seen ${formatDate(since)}`);
    setLanguage('de', '');
    expect(alarmText(hint)).toBe(`Zuletzt gesehen ${formatDate(since)}`);
    // an older hub sends no start: its text stands
    expect(alarmText({ ...hint, since: undefined, text: 'last seen 2026-10-05T12:00:00Z' })).toBe('last seen 2026-10-05T12:00:00Z');
  });

  it('keeps the text of an alarm without a start (older daemons, other checkers)', () => {
    expect(alarmText(a({}))).toBe('borg: connection closed');
    expect(alarmText(a({ text: 'since 2026-10-14T15:01:09Z: borg: connection closed' }))).toBe('since 2026-10-14T15:01:09Z: borg: connection closed');
  });

  it('of a pause is translated too', () => {
    expect(inBoth(() => alarmText(coded('paused-long', {}, { key: 'pause:device', since })))).toEqual([
      `Paused since ${enDate(since)}. Resume it in blackup or with 'blackup resume'.`,
      expect.stringMatching(/^Pausiert seit .*\. Setze die Synchronisation in blackup oder mit «blackup resume» fort\.$/),
    ]);
    expect(inBoth(() => alarmText(coded('pause-stuck', {}, { key: 'pause:syncthing' })))).toEqual([
      "Syncthing does not run, so nothing is synced. See 'blackup status'.",
      'Syncthing läuft nicht, deshalb wird nichts synchronisiert. Mehr zeigt «blackup status».',
    ]);
  });

  // the hub words them for its clients (visible in internal/remote/server.go): "here" would be the own device
  it('of a pause of the hub names the hub', () => {
    const hub = { on_hub: true };
    expect(inBoth(() => alarmText(coded('paused-long', {}, { key: 'pause:device', since, ...hub })))).toEqual([
      `Paused since ${enDate(since)}. Resume it on the hub with 'blackup resume'.`,
      expect.stringMatching(/^Pausiert seit .*\. Setze die Synchronisation auf dem Hub mit «blackup resume» fort\.$/),
    ]);
    expect(inBoth(() => alarmText(coded('pause-stuck', {}, { key: 'pause:syncthing', ...hub })))).toEqual([
      "Syncthing does not run on the hub, so nothing is synced through it. See 'blackup status' on the hub.",
      'Syncthing läuft auf dem Hub nicht, deshalb wird über ihn nichts synchronisiert. Mehr zeigt «blackup status» auf dem Hub.',
    ]);
  });

  it('of other codes stays the daemon\'s: it is the detail', () => {
    setLanguage('de', '');
    for (const code of Object.keys(AlarmCodes).filter((c) => !['ignored-kept', 'paused-long', 'pause-stuck'].includes(c))) {
      expect(alarmText(coded(code)), code).toBe('daemon text');
      expect(alarmText(coded(code, {}, { on_hub: true })), code).toBe('daemon text');
    }
  });
});

const enDate = (d: string) => {
  setLanguage('en', '');
  return formatDate(d);
};

describe('files that were kept', () => {
  const texts = (args: Record<string, string> = {}, over: Partial<AlarmView> = {}) => inBoth(() => alarmText(coded('ignored-kept', args, over)));

  it('one folder', () => {
    expect(texts()).toEqual([
      '"House" was deleted or renamed on another device. Files that are not synced were in it. They are kept here until January 7.',
      '«House» wurde auf einem anderen Gerät gelöscht oder umbenannt. Darin lagen Dateien, die nicht synchronisiert werden. Sie bleiben hier bis zum 7. Januar.',
    ]);
  });

  it('several, or none that is known', () => {
    expect(texts({ more: '1' })).toEqual([
      expect.stringMatching(/^"House" and 1 more were deleted or renamed on another device\. Files that are not synced were in them\. /),
      expect.stringMatching(/^«House» und 1 weiterer Ordner wurden auf einem anderen Gerät gelöscht oder umbenannt\. Darin lagen /),
    ]);
    expect(texts({ more: '3' })).toEqual([expect.stringMatching(/^"House" and 3 more were /), expect.stringMatching(/^«House» und 3 weitere Ordner wurden /)]);
    expect(texts({ path: '', more: '3' })).toEqual([
      expect.stringMatching(/^Something was deleted or renamed on another device\. Files that are not synced were in it\. /),
      expect.stringMatching(/^Ein Ordner wurde auf einem anderen Gerät gelöscht oder umbenannt\. Darin lagen /),
    ]);
    expect(texts({ more: 'x' })).toEqual(texts());
  });

  it('on the hub', () => {
    expect(texts({}, { on_hub: true })).toEqual([
      expect.stringMatching(/ They are kept on the hub until January 7\.$/), expect.stringMatching(/ Sie bleiben auf dem Hub bis zum 7\. Januar\.$/),
    ]);
  });

  it('says nothing about where they are once the hint is over: they may be there or not', () => {
    const over = { resolved: '2027-01-03T00:00:00Z' };
    const what = [
      '"House" was deleted or renamed on another device. Files that are not synced were in it.',
      '«House» wurde auf einem anderen Gerät gelöscht oder umbenannt. Darin lagen Dateien, die nicht synchronisiert werden.',
    ];
    expect(texts({}, over)).toEqual(what);
    expect(texts({}, { ...over, on_hub: true })).toEqual(what);
    expect(alarmFolder(coded('ignored-kept', {}, over))).toBe('');
  });

  it('the date has its year only if it is far away', () => {
    expect(texts({ until: '2028-01-07T12:00:00Z' })).toEqual([expect.stringMatching(/until January 7, 2028\.$/), expect.stringMatching(/bis zum 7\. Januar 2028\.$/)]);
  });

  it('shows what cannot be seen in a name', () => {
    expect(texts({ path: 'a\u202Eb$&{when}' })[0]).toMatch(/^"a<U\+202E>b\$&\{when\}" was /);
  });

  it('is the daemon\'s text, with the folder in it, if the date or the folder is missing', () => {
    for (const args of [{ until: '' }, { until: 'soon' }, { folder: '' }] as Record<string, string>[]) {
      expect(texts(args)).toEqual(['daemon text', 'daemon text']);
      expect(alarmFolder(coded('ignored-kept', args))).toBe('');
    }
  });

  it('alarmFolder: where they are, exactly as the daemon says it, and only for this message', () => {
    expect(alarmFolder(coded('ignored-kept', { folder: '/a\u202Eb/x' }))).toBe('/a\u202Eb/x');
    expect(alarmFolder(coded('backup-failing', { folder: '/x', until: ARGS.until! }))).toBe('');
    expect(alarmFolder(a({}))).toBe('');
  });
});

it('targetText: why there is no target, in both languages, else the daemon\'s words', () => {
  expect(inBoth(() => targetText('not set up', TargetNotSetUp))).toEqual(['not set up', 'nicht eingerichtet']);
  expect(inBoth(() => targetText('https://ntfy.sh (no topic yet)', TargetNoTopic))).toEqual(['https://ntfy.sh (no topic yet)', 'https://ntfy.sh (noch kein Topic)']);
  expect(inBoth(() => targetText(' (no topic yet)', TargetNoTopic))).toEqual(['(no topic yet)', '(noch kein Topic)']);
  expect(inBoth(() => targetText('not set up', undefined))).toEqual(['not set up', 'not set up']);
  expect(inBoth(() => targetText('far away', 'moon'))).toEqual(['far away', 'far away']);
});
