import { en } from './en';
import { de } from './de';

export type Key = keyof typeof en;
type PluralBase<K> = K extends `${infer B}.other` ? B : never;
export type PluralKey = PluralBase<Key>;

const dicts: Record<string, Record<Key, string>> = { en, de };

/** Adding a language = one file plus one line here. */
export const languages: { code: string; name: string }[] = [
  { code: 'en', name: 'English' },
  { code: 'de', name: 'Deutsch' },
];

const current = $state({ code: 'en' });

/** 'system' follows the system locale ("de-CH", "de_DE.UTF-8" → "de"); unknown → English. */
export function resolveLanguage(pref: string, systemLocale: string): string {
  const wanted = pref === 'system' ? (systemLocale.split(/[-_.]/)[0] ?? '').toLowerCase() : pref;
  return Object.hasOwn(dicts, wanted) ? wanted : 'en';
}

export function setLanguage(pref: string, systemLocale: string): void {
  current.code = resolveLanguage(pref, systemLocale);
  if (typeof document !== 'undefined') document.documentElement.lang = current.code; // screen readers read the page in it
}

export function currentLanguage(): string {
  return current.code;
}

/** Whether `key` is a translation key (not a plural base). */
export function hasKey(key: string): key is Key {
  return Object.hasOwn(en, key);
}

type Params = Record<string, string | number>;

export function t(key: Key | PluralKey, params?: Params): string {
  const lang = current.code;
  const dict: Record<string, string> = dicts[lang] ?? en;
  let k: string = key;
  if (!(k in en) && typeof params?.count === 'number') {
    const cat = new Intl.PluralRules(lang).select(params.count);
    k = Object.hasOwn(dict, `${key}.${cat}`) ? `${key}.${cat}` : `${key}.other`;
  }
  const text = dict[k] ?? (en as Record<string, string>)[k] ?? k;
  return text.replace(/\{(\w+)\}/g, (whole, name: string) => {
    const v = params?.[name];
    if (v === undefined) return whole;
    return typeof v === 'number' ? new Intl.NumberFormat(lang).format(v) : v;
  });
}

export function formatDate(d: string | Date, seconds = false): string {
  return new Intl.DateTimeFormat(current.code, { dateStyle: 'medium', timeStyle: seconds ? 'medium' : 'short' }).format(new Date(d));
}

/** Short, for a table: day and time, of another year the date instead. */
export function formatDay(d: string): string {
  const at = new Date(d);
  const rest: Intl.DateTimeFormatOptions = at.getFullYear() === new Date().getFullYear() ? { hour: 'numeric', minute: '2-digit' } : { year: 'numeric' };
  return new Intl.DateTimeFormat(current.code, { day: 'numeric', month: 'short', ...rest }).format(at);
}

const byteUnits = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];

export function formatBytes(n: number): string {
  let v = n;
  let i = 0;
  while (Math.abs(v) >= 1024 && i < byteUnits.length - 1) {
    v /= 1024;
    i++;
  }
  return `${new Intl.NumberFormat(current.code, { maximumFractionDigits: 1 }).format(v)} ${byteUnits[i]}`;
}

export function formatDuration(seconds: number, unitDisplay: 'short' | 'long' = 'short'): string {
  const steps: [Intl.NumberFormatOptions['unit'], number][] = [['day', 86400], ['hour', 3600], ['minute', 60]];
  for (const [unit, size] of steps) {
    if (seconds >= size && seconds % size === 0) {
      return new Intl.NumberFormat(current.code, { style: 'unit', unit, unitDisplay }).format(seconds / size);
    }
  }
  const pick = steps.find(([, size]) => seconds >= size);
  if (pick) {
    return new Intl.NumberFormat(current.code, { style: 'unit', unit: pick[0], unitDisplay, maximumFractionDigits: 1 })
      .format(seconds / pick[1]);
  }
  return new Intl.NumberFormat(current.code, { style: 'unit', unit: 'second', unitDisplay }).format(seconds);
}

/** completion is 0..100 as the daemon reports it. */
export function formatPercent(completion: number): string {
  return new Intl.NumberFormat(current.code, { style: 'percent', maximumFractionDigits: 1 }).format(completion / 100);
}
