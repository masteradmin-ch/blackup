// The site looks like the window: same logo, same colours. If the window changes, this says so.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { it } from 'node:test';

const read = (path) => readFileSync(new URL(path, import.meta.url), 'utf8');

function colours(css, selector) {
  const at = css.indexOf(`${selector} {`);
  assert.ok(at >= 0, selector);
  return Object.fromEntries([...css.slice(css.indexOf('{', at), css.indexOf('}', at)).matchAll(/--(\w+):\s*(#\w+|\dpx);/g)].map((match) => [match[1], match[2]]));
}

it('has the logo of the window', () => {
  const paths = (text) => [...text.matchAll(/ d="([^"]+)"/g)].map((match) => match[1]);
  assert.deepEqual(paths(read('../src/components/Wordmark.astro')), paths(read('../../gui/src/lib/ui/Wordmark.svelte')));
  assert.deepEqual(paths(read('../social/preview.html')), paths(read('../../gui/src/lib/ui/Wordmark.svelte')));
  assert.equal(read('../public/favicon.svg'), read('../../gui/src-tauri/icons/src/icon-small-app.svg'));
});

it('has the colours of the window', () => {
  const site = read('../src/styles/site.css');
  const app = read('../../gui/src/app.css');
  const light = colours(app, ':root');
  const dark = { ...light, ...colours(app, ':root[data-theme="dark"]') };
  for (const [selector, theirs] of [[":root[data-theme='light']", light], [':root', dark]]) {
    const ours = colours(site, selector);
    assert.ok(Object.keys(ours).length >= 10);
    for (const [name, value] of Object.entries(ours)) assert.equal(value, theirs[name], `--${name} in ${selector}`);
  }
});

it('says the same in the picture for chats as on the home page', () => {
  const headings = [...read('../src/home/texts.ts').matchAll(/heading: '([^']+)'/g)].map((match) => match[1]);
  assert.equal(headings.length, 2);
  for (const heading of headings) assert.ok(read('../social/preview.html').includes(`>${heading}<`), `${heading}: change site/social/preview.html and render it`);
});
