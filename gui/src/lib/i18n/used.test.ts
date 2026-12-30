import { expect, it } from 'vitest';
import { en } from './en';

const files = import.meta.glob(['../../**/*.{ts,svelte}', '!../../**/*.test.ts', '!./en.ts', '!./de.ts'], { query: '?raw', import: 'default', eager: true }) as Record<string, string>;
const code = Object.values(files).join('\n');

/** What is put together, `explorer.source.${e.source}` or `explorer.restore.${kind}.back`, with anything in its holes. */
const composed = [...code.matchAll(/`((?:versions|explorer)\.[\w.]*\$\{[^`]*)`/g)]
  .map((m) => new RegExp(`^${m[1]!.replaceAll('.', '\\.').replace(/\$\{[^}]*\}/g, '[\\w-]+')}$`));

/** By its name, as a plural, or put together. */
function isUsed(key: string): boolean {
  const names = [key, key.replace(/\.(one|other)$/, '')];
  return names.some((n) => code.includes(`'${n}'`) || composed.some((c) => c.test(n)));
}

it('every text about earlier versions is used', () => {
  expect(Object.keys(files).length).toBeGreaterThan(50);
  expect(isUsed('versions.inPlaceText')).toBe(false); // of the old tab
  expect(Object.keys(en).filter((k) => /^(versions|explorer)\./.test(k) && !isUsed(k))).toEqual([]);
});
