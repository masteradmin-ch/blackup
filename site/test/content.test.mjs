import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { afterEach, beforeEach, describe, it } from 'node:test';
import sharp from 'sharp';
import { checkSite } from '../lib/check.mjs';
import { buildContent } from '../lib/content.mjs';
import { chapters as realChapters } from '../pages.mjs';

let root;
beforeEach(() => (root = mkdtempSync(join(tmpdir(), 'blackup-site-'))));
afterEach(() => rmSync(root, { recursive: true, force: true }));

const chapters = [
  { en: 'One', de: 'Eins', pages: [{ slug: 'a' }, { slug: 'b' }] },
  { en: 'Two', de: 'Zwei', pages: [{ slug: 'c' }, { slug: 'old', source: 'docs/old' }] },
];
function put(files) {
  for (const [name, content] of Object.entries(files)) {
    mkdirSync(dirname(join(root, name)), { recursive: true });
    writeFileSync(join(root, name), content);
  }
}
async function putFilm(lang, name) {
  put({ [`films/${lang}/${name}.mp4`]: 'film', [`films/${lang}/${name}.jpg`]: await sharp({ create: { width: 20, height: 10, channels: 3, background: '#000' } }).jpeg().toBuffer() });
}
const build = (options = {}) => buildContent({ repo: root, site: join(root, 'site'), films: join(root, 'films'), base: '/', chapters, homeFilm: 'home', ...options });
const film = (lang, name) => `[Film: ${name} ${lang}](https://blackup.app/films/${lang}/${name}.mp4)`;

describe('the content', () => {
  beforeEach(async () => {
    for (const lang of ['en', 'de']) for (const name of ['home', 'x']) await putFilm(lang, name);
    put({
      'docs/guide/a.md': `# A page\n\n${film('en', 'x')}\n\n[old](../old.md)\n`,
      'docs/guide/a.de.md': `# Seite A\n\n${film('de', 'x')}\n`,
      'docs/old.md': '# Old\n\nText.\n',
      'gui/package.json': '{ "version": "1.2.3" }',
    });
  });

  it('has the written pages in both languages, and names the others', async () => {
    const result = await build();
    assert.deepEqual(result.missing, ['b', 'c']);
    assert.deepEqual(result.chapters.map((chapter) => chapter.pages.map((page) => page.slug)), [['a'], ['old']]);
    assert.match(readFileSync(join(root, 'site/src/content/docs/a.md'), 'utf8'), /^---\ntitle: "A page"\n[^]*edit\/main\/docs\/guide\/a\.md"\n---\n\n<figure/);
    assert.match(readFileSync(join(root, 'site/src/content/docs/de/a.md'), 'utf8'), /title: "Seite A"/);
    assert.ok(result.notes.some((note) => note.startsWith('docs/old.de.md does not exist')));
  });

  it('has the films, and the list of them for each language', async () => {
    await build();
    assert.ok(existsSync(join(root, 'site/public/films/de/x.mp4')));
    const { films, home, titles } = JSON.parse(readFileSync(join(root, 'site/src/generated/site.json'), 'utf8'));
    assert.deepEqual(films.de, [{ name: 'x', caption: 'x de', slug: 'a', chapter: 'Eins', title: 'Seite A', lang: 'de', size: { width: 20, height: 10 } }]);
    assert.deepEqual(home.sizes.en, { width: 20, height: 10 });
    assert.equal(titles.de.old, 'Old');
  });

  it('knows the version, and the command that the page "install" gives', async () => {
    const chapter = [{ en: 'One', de: 'Eins', pages: [{ slug: 'install' }, { slug: 'a' }, { slug: 'old', source: 'docs/old' }] }];
    const text = '# Install\n\n```bash\nsudo dnf install syncthing\n```\n\n```bash\ncurl -O https://x.org/install.sh\nbash install.sh\n```\n';
    put({ 'docs/guide/install.md': text });
    await build({ chapters: chapter });
    const site = JSON.parse(readFileSync(join(root, 'site/src/generated/site.json'), 'utf8'));
    assert.equal(site.version, '1.2.3');
    assert.equal(site.install, 'curl -O https://x.org/install.sh\nbash install.sh');
    put({ 'docs/guide/install.md': '# Install\n' });
    await assert.rejects(build({ chapters: chapter }), /install\.md: no block with the command/);
  });

  it('takes away what is no longer there', async () => {
    await build();
    rmSync(join(root, 'docs/guide/a.de.md'));
    rmSync(join(root, 'films/de/x.mp4'));
    await build();
    assert.ok(!existsSync(join(root, 'site/src/content/docs/de/a.md')));
    assert.ok(!existsSync(join(root, 'site/public/films/de/x.jpg')));
  });

  it('is refused when a page is missing in the navigation or has no English text', async () => {
    put({ 'docs/guide/d.md': '# D\n', 'docs/new.de.md': '# Neu\n', 'docs/guide/b.de.md': '# B\n' });
    await assert.rejects(build(), (error) => ['docs/guide/d.md is missing in the navigation', 'docs/new.de.md is missing in the navigation', 'docs/guide/b.de.md has no English page'].every((part) => error.message.includes(part)));
  });

  it('is refused when a film is missing, unless that is allowed', async () => {
    rmSync(join(root, 'films/en/x.jpg'));
    rmSync(join(root, 'films/de/home.mp4'));
    await assert.rejects(build(), (error) => error.message.includes('en/x.mp4') && error.message.includes('home page: the film de/home.mp4'));
    assert.equal((await build({ allowMissingFilms: true })).notes.filter((note) => note.includes('is missing')).length, 2);
  });
});

describe('the finished site', () => {
  const check = (files, base = '/') => {
    put(Object.fromEntries(Object.entries(files).map(([name, content]) => [`dist/${name}`, content])));
    return checkSite(join(root, 'dist'), { origin: 'https://example.org', base });
  };

  it('is right when every address leads somewhere', () => {
    assert.deepEqual(check({
      'index.html': '<a href="/x/a/#two">a</a><a href="https://other.org/">b</a><a href="mailto:a@b.c">c</a><link rel="canonical" href="https://example.org/x/"><img src="data:x">',
      'a/index.html': '<h2 id="two">2</h2><a href="#two">a</a><a href="../">up</a><video src="/x/f.mp4"></video>',
      'f.mp4': '',
    }, '/x/'), []);
  });

  it('is refused with broken links, missing anchors and addresses outside the base path', () => {
    const wrong = check({ 'index.html': '<a href="/x/gone/">a</a><a href="#gone">b</a><a href="/a/">c</a><a href="/x/a">d</a><img src="/x/gone.png">', 'a/index.html': '' }, '/x/');
    assert.equal(wrong.length, 5, wrong.join('\n'));
  });

  it('is refused when the picture for chats does not exist', () => {
    const page = (address) => ({ 'index.html': `<meta property="og:image" content="${address}">`, 'a.png': '' });
    assert.deepEqual(check(page('https://example.org/a.png')), []);
    assert.equal(check(page('https://example.org/b.png')).length, 1);
    assert.equal(check(page('https://other.org/a.png')).length, 1);
  });

  it('is refused when it loads from other servers', () => {
    const wrong = check({
      'index.html': '<script src="https://o.org/a.js"></script><link rel="stylesheet" href="//o.org/a.css"><img src="data:," srcset="https://o.org/a.png 2x"><div style="background:url(https://o.org/b.png)">',
      'a.css': '@import "https://o.org/c.css"; a { background: url("https://o.org/d.png") }',
    });
    assert.equal(wrong.length, 6, wrong.join('\n'));
  });
});

describe('the navigation', () => {
  const slugs = realChapters.flatMap((chapter) => chapter.pages.map((page) => page.slug));

  it('names every page once, and none that the site has itself', () => {
    assert.equal(new Set(slugs).size, slugs.length);
    for (const slug of slugs) assert.ok(/^[a-z0-9-]+$/.test(slug) && !['de', 'films', 'index', '404'].includes(slug), slug);
  });

  it('is what SLUGS.md says', () => {
    const text = readFileSync(new URL('../SLUGS.md', import.meta.url), 'utf8');
    const listed = [...text.matchAll(/^\| [^|]+ \| `([^`]+)` \|/gm)].map((match) => match[1]);
    assert.deepEqual(listed, slugs, 'run npm run slugs');
  });
});
