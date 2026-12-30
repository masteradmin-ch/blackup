import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import { convert } from '../lib/convert.mjs';

const files = {
  'docs/guide/pause.md': { page: 'pause', lang: 'en', title: 'Pause', titleAnchor: 'pause' },
  'docs/guide/pause.de.md': { page: 'pause', lang: 'de', title: 'Pause', titleAnchor: 'pause' },
  'docs/hub.md': { page: 'hub', lang: 'en', title: 'The <hub> & more', titleAnchor: 'the-hub--more' },
  'docs/guide/limits.md': { planned: true },
  'scripts/install.sh': { address: 'https://github.com/x/y/blob/main/scripts/install.sh' },
};
const films = { en: { pause: { width: 2080, height: 1520 } }, de: { pause: { width: 2080, height: 1520 } } };

function run(source, options = {}) {
  return convert(source, {
    file: 'docs/guide/page.md',
    lang: 'en',
    base: '/',
    resolve: (path) => files[path] ?? null,
    image: (path) => (path === 'docs/screenshots/a.png' ? '../../a.png' : null),
    film: (lang, name) => films[lang]?.[name] ?? null,
    ...options,
  });
}
/** The body of a page with this text, which must be without errors. */
function body(text, options) {
  const result = run(`# Page\n\n${text}\n`, options);
  assert.deepEqual(result.errors, []);
  return result.body.trim();
}
const errors = (text, options) => run(`# Page\n\n${text}\n`, options).errors;

describe('title and language line', () => {
  it('takes the title from the first heading and leaves it out of the text', () => {
    const result = run('# Set `config.json` *now*\n\nText.\n\n## Part\n');
    assert.equal(result.title, 'Set config.json now');
    assert.equal(result.body, 'Text.\n\n## Part\n');
    assert.equal(result.description, 'Text.');
  });

  it('wants a title in the first line', () => {
    assert.match(run('Text.\n\n# Late\n').errors[0], /first line must be the title/);
  });

  it('drops the line to the other language in all its forms', () => {
    for (const line of ['*Deutsch: [page.de.md](page.de.md)*', '[Deutsch](page.de.md)', 'Deutsch: [diese Seite](page.de.md)']) {
      const result = run(`# Page\n\n${line}\n\nText.\n`);
      assert.deepEqual(result.errors, [], line);
      assert.equal(result.body, 'Text.\n', line);
      assert.equal(result.description, 'Text.', line);
    }
    const note = '> **Hinweis:** Dies ist die deutsche Übersetzung von [page.md](page.md).\n> Massgeblich ist die englische Fassung; bei Abweichungen gilt sie.';
    assert.equal(run(`# Seite\n\n${note}\n\nText.\n`, { file: 'docs/guide/page.de.md', lang: 'de' }).body, 'Text.\n');
    assert.equal(run('# Page\n*Deutsch: [page.de.md](page.de.md)*\n\nText.\n').body, 'Text.\n');
  });

  it('keeps a first paragraph that only mentions the other language', () => {
    const text = 'This page is about syncing. There is much more to say, see [the German page](page.de.md) too.';
    const result = run(`# Page\n\n${text}\n`, { resolve: () => ({ page: 'page', lang: 'de' }) });
    assert.match(result.body, /This page is about syncing/);
  });
});

describe('links', () => {
  it('lead from page to page, with the anchor and the base path', () => {
    assert.equal(body('[a](pause.md) [b](pause.de.md#stop) [c](../hub.md#x)', { base: '/blackup/' }), '[a](/blackup/pause/) [b](/blackup/de/pause/#stop) [c](/blackup/hub/#x)');
  });

  it('to the title of a page lead to its top', () => {
    assert.equal(body('[a](pause.md#pause) [b](#page) [c](#other)'), '[a](/pause/) [b](#_top) [c](#other)');
  });

  it('to other files of the repo lead to GitHub', () => {
    assert.equal(body('[a](../../scripts/install.sh)'), '[a](https://github.com/x/y/blob/main/scripts/install.sh)');
  });

  it('to other sites stay, those to this site go to where it lies', () => {
    assert.equal(body('[a](https://syncthing.net) <https://x.org> [b](https://blackup.app/de/pause/#x)', { base: '/blackup/' }), '[a](https://syncthing.net) <https://x.org> [b](/blackup/de/pause/#x)');
  });

  it('named after their file are named after its page', () => {
    assert.equal(body('[pause.md](pause.md), [hub.md §2](../hub.md#2-b), [`docs/hub.md`](../hub.md), [my hub.md](../hub.md)'), '[Pause](/pause/), [The &lt;hub&gt; &amp; more §2](/hub/#2-b), [The &lt;hub&gt; &amp; more](/hub/), [my hub.md](/hub/)');
  });

  it('with a title, with brackets in the text, twice on a line and by reference', () => {
    assert.equal(body('[pause.md is [here]](pause.md "pause.md") [x](pause.md)'), '[Pause is [here]](/pause/ "pause.md") [x](/pause/)');
    assert.equal(body('[a][p]\n\n[p]: pause.md'), '[a][p]\n\n[p]: /pause/');
  });

  it('in code stay as they are', () => {
    const text = '`[a](gone.md)`\n\n```md\n[a](gone.md) <pool>\n[Film: x](https://blackup.app/films/en/gone.mp4)\n```';
    assert.equal(body(text), text);
  });

  it('that lead nowhere are errors with file and line', () => {
    assert.deepEqual(errors('Text.\n\n[a](gone.md)'), ['docs/guide/page.md:5: broken link to gone.md']);
    assert.equal(errors('[a][p]\n\n[p]: gone.md').length, 1);
    assert.equal(errors('[a](/pause.md)').length, 1);
  });

  it('to a page that is not written yet are errors, or only text when that is allowed', () => {
    assert.match(errors('See [the *limits*](limits.md#x).')[0], /planned but not written/);
    const result = run('# Page\n\nSee [the *limits*](limits.md#x).\n', { allowMissingPages: true });
    assert.deepEqual(result.errors, []);
    assert.equal(result.body, 'See the *limits*.\n');
    assert.equal(result.notes.length, 1);
    assert.equal(errors('[a](gone.md)', { allowMissingPages: true }).length, 1);
  });
});

describe('words in angle brackets', () => {
  it('are shown and not taken for a tag', () => {
    assert.equal(body('Use <words> and </words> for <hub-id> or <code>.'), 'Use &lt;words> and &lt;/words> for &lt;hub-id> or &lt;code>.');
  });

  it('alone on a line do not hide what follows', () => {
    assert.equal(body('<pool>\n[a](pause.md) <device>'), '&lt;pool>\n[a](/pause/) &lt;device>');
  });

  it('leave real HTML and comments alone', () => {
    const text = '<a id="old"></a>\n\nPress <kbd>K</kbd><br>twice. <!-- note -->';
    assert.equal(body(text), text);
  });
});

describe('pictures', () => {
  it('are found where they lie', () => assert.equal(body('![a.png](../screenshots/a.png)'), '![a.png](../../a.png)'));
  it('that do not exist are errors', () => assert.match(errors('![a](../screenshots/b.png)')[0], /does not exist/));
  it('from other servers are errors', () => assert.match(errors('![a](https://x.org/b.png)')[0], /another server/));
});

describe('films', () => {
  const link = (name = 'pause', lang = 'en') => `[Film: Pause "now" & go on](https://blackup.app/films/${lang}/${name}.mp4)`;

  it('become a video with still picture, size, controls and caption, and do not start by themselves', () => {
    const result = run(`# Page\n\n${link()}\n`, { base: '/blackup/' });
    assert.deepEqual(result.errors, []);
    assert.match(result.body, /^<figure class="film not-content" id="film-pause"><video [^\n]*<\/figure>\n$/);
    for (const part of ['src="/blackup/films/en/pause.mp4"', 'poster="/blackup/films/en/pause.jpg"', 'width="2080"', ' controls ', ' muted ', ' preload="none"']) assert.ok(result.body.includes(part), part);
    assert.ok(!result.body.includes('autoplay'));
    assert.ok(result.body.includes('<figcaption>Pause &quot;now&quot; &amp; go on</figcaption>'));
    assert.deepEqual(result.films, [{ name: 'pause', caption: 'Pause "now" & go on' }]);
  });

  it('are found inside a list and one below the other', () => {
    assert.match(body(`1. Step\n\n   ${link()}\n2. Next`), /^1\. Step\n\n {3}<figure .*<\/figure>\n2\. Next$/);
    assert.equal(run(`# Page\n\n${link()}\n${link()}\n`).films.length, 2);
  });

  it('that are missing are errors, or a note and a place holder when that is allowed', () => {
    assert.match(errors(link('gone'))[0], /page\.md:3: the film en\/gone\.mp4 or its still picture is missing/);
    const result = run(`# Page\n\n${link('gone')}\n`, { allowMissingFilms: true });
    assert.deepEqual(result.errors, []);
    assert.equal(result.notes.length, 1);
    assert.match(result.body, /still missing/);
    assert.ok(!result.body.includes('<video'));
  });

  it('in the middle of a text or in the other language are errors', () => {
    assert.match(errors(`Look: ${link()}`)[0], /line of its own/);
    assert.match(errors(link('pause', 'de'))[0], /another language/);
  });
});
