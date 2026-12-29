import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

const css = readFileSync('src/app.css', 'utf8'); // vitest gives imported style sheets as empty

/** The custom properties of the first block with this selector. */
function block(selector: string): Record<string, string> {
  const at = css.indexOf(`${selector} {`);
  if (at < 0) throw new Error(`no block ${selector} in app.css`);
  const body = css.slice(css.indexOf('{', at) + 1, css.indexOf('}', at));
  return Object.fromEntries([...body.matchAll(/--([\w-]+):\s*([^;]+);/g)].map((m) => [m[1]!, m[2]!.trim()]));
}

/** WCAG 2 relative luminance of #rgb or #rrggbb. */
function luminance(hex: string): number {
  if (!/^#([0-9a-f]{3}|[0-9a-f]{6})$/i.test(hex)) throw new Error(`not a plain colour: ${hex}`);
  const full = hex.length === 4 ? [...hex.slice(1)].map((c) => c + c).join('') : hex.slice(1);
  const [r, g, b] = [0, 2, 4].map((i) => {
    const c = parseInt(full.slice(i, i + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  }) as [number, number, number];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

const light = block(':root');
const themes = { light, dark: { ...light, ...block(':root[data-theme="dark"]') } };

const PAIRS: [text: string, background: string][] = [
  ...['ink', 'mut', 'ok', 'warn', 'sync'].flatMap((c) => ['bg', 'panel', 'head'].map((b) => [c, b] as [string, string])),
  ['accfg', 'acc'],
  ['smut', 'side'],
  ['bg', 'ink'], // short messages at the bottom
  // signs and counts on a state colour
  ['panel', 'ok'], ['panel', 'warn'], ['panel', 'sync'], ['panel', 'mut'],
];

describe('design tokens', () => {
  it('the measure is right', () => {
    expect(contrast('#000', '#fff')).toBeCloseTo(21, 5);
    expect(contrast('#777777', '#fff')).toBeCloseTo(4.48, 2);
  });

  it.each(Object.keys(themes) as (keyof typeof themes)[])('%s: every text is readable on its background', (name) => {
    const v = themes[name];
    const low = PAIRS.map(([t, b]) => ({ pair: `${t} on ${b}`, ratio: contrast(v[t]!, v[b]!) })).filter((p) => p.ratio < 4.5);
    expect(low).toEqual([]);
    expect(contrast('#ffffff', v.side!)).toBeGreaterThanOrEqual(4.5);
  });

  it('only known variables are used', () => {
    const sources = import.meta.glob('./**/*.svelte', { query: '?raw', import: 'default', eager: true }) as Record<string, string>;
    const unknown = Object.entries({ ...sources, 'app.css': css }).flatMap(([file, text]) => [...text.matchAll(/var\(--([\w-]+)/g)]
      .filter((m) => !(m[1]! in light)).map((m) => `${file}: --${m[1]}`));
    expect(Object.keys(sources).length).toBeGreaterThan(20);
    expect(unknown).toEqual([]);
  });
});
