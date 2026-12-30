import { afterEach, describe, expect, it, vi } from 'vitest';
import { en } from './en';
import { de } from './de';
import {
  currentLanguage, formatBytes, formatDay, formatDuration, formatPercent, languages, resolveLanguage, setLanguage, t,
} from './index.svelte';

afterEach(() => setLanguage('en', 'en-US'));

const placeholders = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();

it('tells screen readers in which language the page is', () => {
  setLanguage('de', '');
  expect(document.documentElement.lang).toBe('de');
  setLanguage('en', '');
  expect(document.documentElement.lang).toBe('en');
});

describe('language files', () => {
  it('de has exactly the keys of en', () => {
    expect(Object.keys(de).sort()).toEqual(Object.keys(en).sort());
  });
  it('de uses the same placeholders as en for every key', () => {
    for (const k of Object.keys(en) as (keyof typeof en)[]) {
      expect(placeholders(de[k]), k).toEqual(placeholders(en[k]));
    }
  });
  it('no empty texts', () => {
    for (const [k, v] of [...Object.entries(en), ...Object.entries(de)]) expect(v.trim(), k).not.toBe('');
  });
  it('every plural base has one and other', () => {
    for (const k of Object.keys(en)) {
      if (k.endsWith('.one')) expect(Object.keys(en), k).toContain(k.replace(/\.one$/, '.other'));
    }
  });
  // G10: a reset keeps the replaced state as an earlier version on this device, not as a copy next to it
  it('the reset texts name where the replaced state goes', () => {
    for (const k of ['explorer.restore.keep', 'explorer.restore.keepOpen'] as const) {
      expect(en[k]).toContain(`${en['explorer.source.local']} as an earlier version`);
      expect(de[k]).toContain(`${de['explorer.source.local']} als frühere Version`);
    }
  });
  it('the conflict texts speak of files and versions, not of copies', () => {
    for (const [k, v] of [...Object.entries(en), ...Object.entries(de)]) {
      expect(v, k).not.toMatch(/conflict cop|Konfliktkopie/i);
      if (/^(conflicts|detail)\./.test(k)) expect(v, k).not.toMatch(/\bcop(y|ies)\b|\bKopien?\b/i);
    }
  });
  it('lists English first', () => {
    expect(languages[0]).toEqual({ code: 'en', name: 'English' });
    expect(languages.map((l) => l.code)).toContain('de');
  });
});

describe('selection', () => {
  it('follows the system language when available', () => {
    expect(resolveLanguage('system', 'de-CH')).toBe('de');
    expect(resolveLanguage('system', 'de_DE.UTF-8')).toBe('de');
  });
  it('falls back to English for unknown languages', () => {
    expect(resolveLanguage('system', 'fr-FR')).toBe('en');
    expect(resolveLanguage('system', '')).toBe('en');
    expect(resolveLanguage('xx', 'de-DE')).toBe('en');
  });
  it('does not accept inherited object keys as languages', () => {
    expect(resolveLanguage('toString', 'de-DE')).toBe('en');
    expect(resolveLanguage('system', 'constructor')).toBe('en');
  });
  it('a manual choice wins over the system', () => {
    expect(resolveLanguage('en', 'de-DE')).toBe('en');
    expect(resolveLanguage('de', 'en-US')).toBe('de');
  });
  it('switching takes effect immediately', () => {
    setLanguage('de', 'en-US');
    expect(currentLanguage()).toBe('de');
    expect(t('common.cancel')).toBe(de['common.cancel']);
    setLanguage('system', 'en-US');
    expect(t('common.cancel')).toBe(en['common.cancel']);
  });
});

describe('t', () => {
  it('fills placeholders and keeps unknown ones', () => {
    expect(t('banner.down.reason', { reason: 'socket gone' })).toBe('Reason: socket gone');
    expect(t('banner.down.reason')).toBe('Reason: {reason}');
  });
  it('picks plural forms', () => {
    expect(t('versions.files', { count: 1 })).toBe('1 file');
    expect(t('versions.files', { count: 3 })).toBe('3 files');
    setLanguage('de', '');
    expect(t('versions.files', { count: 1 })).toBe('1 Datei');
    expect(t('versions.files', { count: 0 })).toBe('0 Dateien');
  });
  it('formats numbers in placeholders per language', () => {
    setLanguage('de', '');
    expect(t('versions.files', { count: 1200 })).toBe('1.200 Dateien');
  });
});

describe('texts', () => {
  it('the too-old notice names both versions', () => {
    const text = t('banner.tooOld.text', { daemon: '0.3.0', gui: '0.4.0' });
    expect(text).toContain('0.3.0');
    expect(text).toContain('0.4.0');
  });
  it('uses no dashes as separators', () => {
    for (const [k, v] of [...Object.entries(en), ...Object.entries(de)]) {
      expect(v, k).not.toMatch(/ [–—] /);
    }
  });
});

describe('formatters', () => {
  it('formats bytes with binary units', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(1536)).toBe('1.5 KiB');
    expect(formatBytes(5 * 1024 ** 3)).toBe('5 GiB');
    setLanguage('de', '');
    expect(formatBytes(1536)).toBe('1,5 KiB');
  });
  it('formats durations with the largest fitting unit', () => {
    expect(formatDuration(45)).toBe('45 sec');
    expect(formatDuration(300)).toBe('5 min');
    expect(formatDuration(7200)).toBe('2 hr');
    expect(formatDuration(172800)).toBe('2 days');
  });
  it('formats a day with the time, of another year with the year', () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date('2027-01-02T10:00:00') });
    expect(formatDay('2027-01-01T14:32:00')).toMatch(/^Jan 1, 2:32\sPM$/);
    expect(formatDay('2026-12-20T14:32:00')).toBe('Dec 20, 2026');
    vi.useRealTimers();
  });
  it('formats percent from 0..100', () => {
    expect(formatPercent(42.42)).toBe('42.4%');
    expect(formatPercent(100)).toBe('100%');
  });
});
