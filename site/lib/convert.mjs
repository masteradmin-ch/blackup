// Turns one Markdown file of the repo, written for GitHub, into one page of the site.
//
// The text is parsed only to find the places; the changes are made in the source text itself, so
// everything that is not named here reaches the site exactly as it was written.
import { posix } from 'node:path';
import GithubSlugger from 'github-slugger';
import { fromMarkdown } from 'mdast-util-from-markdown';
import { gfmFromMarkdown } from 'mdast-util-gfm';
import { gfm } from 'micromark-extension-gfm';
import { visit } from 'unist-util-visit';

export const SITE = 'https://blackup.app/';
const FILM = /^https:\/\/blackup\.app\/films\/([a-z]+)\/([a-z0-9-]+)\.mp4$/;

const parse = (text) => fromMarkdown(text, { extensions: [gfm()], mdastExtensions: [gfmFromMarkdown()] });

// The HTML the docs may use. Everything else in angle brackets is a word somebody forgot to put in
// backticks, such as <pool>; the browser would take it for a tag and show nothing.
const OTHER_THAN_HTML = /<(?!\/?(?:a|br|details|kbd|sub|summary|sup)(?=[\s/>])|!--)/g;

export const escapeHtml = (text) =>
  text.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;');

/** The text of a node as it is read, without the marks. */
export function plainText(node) {
  if ('value' in node) return node.type === 'html' ? '' : node.value;
  if (node.type === 'break') return ' ';
  return (node.children ?? []).map(plainText).join('');
}

function replaceIn(text, edits) {
  let result = text;
  for (const { start, end, text: replacement } of edits.toSorted((a, b) => b.start - a.start)) {
    result = result.slice(0, start) + replacement + result.slice(end);
  }
  return result;
}

const span = (node) => ({ start: node.position.start.offset, end: node.position.end.offset });

function escapeWords(text) {
  const edits = [];
  visit(parse(text), 'html', (node) => {
    const { start, end } = span(node);
    const source = text.slice(start, end);
    const escaped = source.replace(OTHER_THAN_HTML, '&lt;');
    if (escaped !== source) edits.push({ start, end, text: escaped });
  });
  // A word that stood alone on its line hid the Markdown below it from the parser: look again.
  return edits.length ? escapeWords(replaceIn(text, edits)) : text;
}

/** x.md for x.de.md and the other way round. */
const twin = (file) => (file.endsWith('.de.md') ? file.replace(/\.de\.md$/, '.md') : file.replace(/\.md$/, '.de.md'));

const firstSentences = (text) => {
  const clean = text.replace(/\s+/g, ' ').trim();
  if (clean.length <= 160) return clean;
  const cut = clean.slice(0, 160);
  const sentence = cut.lastIndexOf('. ');
  return sentence > 60 ? cut.slice(0, sentence + 1) : cut.slice(0, cut.lastIndexOf(' ')) + ' …';
};

/** One film as HTML in one line, so that it also stays one block inside a list. */
export function filmHtml({ name, lang, caption, base, size }) {
  const text = escapeHtml(caption);
  const address = `${base}films/${lang}/${name}`;
  const film = size
    ? `<video src="${address}.mp4" poster="${address}.jpg" width="${size.width}" height="${size.height}" aria-label="${text}" controls muted playsinline preload="none"></video>`
    : `<div class="film-missing">${lang === 'de' ? 'Dieser Film fehlt noch.' : 'This film is still missing.'}</div>`;
  return `<figure class="film not-content" id="film-${name}">${film}<figcaption>${text}</figcaption></figure>`;
}

/**
 * file: path in the repo, for example docs/guide/pause.de.md. lang: en or de. base: the path the site
 * lies under, with a slash at both ends.
 * resolve(path): what a path in the repo is: { page: slug, lang, title, titleAnchor }, { planned: true }, { address } or null.
 * image(path): what to write for a picture, or null if there is none.
 * film(lang, name): { width, height } of its still picture, or null if the film does not exist.
 * allowMissingFilms, allowMissingPages: go on with a note in place of an error.
 *
 * Returns { title, description, body, films: [{ name, caption }], errors, notes }.
 */
export function convert(source, { file, lang, base, resolve, image, film, allowMissingFilms = false, allowMissingPages = false }) {
  const errors = [];
  const notes = [];
  const films = [];
  const text = escapeWords(source.replaceAll('\r\n', '\n'));
  const tree = parse(text);
  const edits = [];
  const at = (node) => `${file}:${node.position.start.line}`;

  const [heading, second] = tree.children;
  if (heading?.type !== 'heading' || heading.depth !== 1) {
    return { title: '', description: '', body: '', films, errors: [`${file}: the first line must be the title, "# …"`], notes };
  }
  const title = plainText(heading).trim();
  const titleAnchor = new GithubSlugger().slug(title);
  edits.push({ ...span(heading), text: '' });

  const isLanguageLine = (node) => {
    if (node?.type !== 'paragraph' && node?.type !== 'blockquote') return false;
    let found = false;
    let words = plainText(node);
    visit(node, 'link', (link) => {
      if (posix.join(posix.dirname(file), link.url) !== twin(file)) return;
      found = true;
      words = words.replace(plainText(link), '');
    });
    // In a quote it is the note about the translation; in a paragraph only the name of the language.
    return found && (node.type === 'blockquote' || words.length < 20);
  };
  const languageLine = isLanguageLine(second) ? second : null;
  if (languageLine) edits.push({ ...span(languageLine), text: '' });

  const place = (path, anchor) => `${base}${path.lang === 'en' ? '' : `${path.lang}/`}${path.page}/${anchor ? `#${anchor}` : ''}`;

  /** The new address of a link, or null to leave it as it is; undefined takes the link away and keeps its words. */
  function newAddress(url, node) {
    if (url.startsWith(SITE)) return base + url.slice(SITE.length);
    if (/^[a-z][a-z0-9+.-]*:/i.test(url) || url.startsWith('//')) return null;
    const [path, anchor = ''] = url.split('#');
    if (!path) return decodeURIComponent(anchor) === titleAnchor ? '#_top' : null;
    const target = posix.join(posix.dirname(file), decodeURIComponent(path));
    const found = path.startsWith('/') ? null : resolve(target);
    if (found?.page) return place(found, anchor && decodeURIComponent(anchor) === found.titleAnchor ? '' : anchor);
    if (found?.address) return found.address + (anchor ? `#${anchor}` : '');
    if (found?.planned && allowMissingPages) {
      notes.push(`${at(node)}: the page ${target} does not exist yet, its link is only text`);
      return undefined;
    }
    errors.push(`${at(node)}: broken link to ${url}${found?.planned ? ' (the page is planned but not written)' : ''}`);
    return null;
  }

  /** Writes `address` in place of `url`, which stands somewhere after `from`. */
  function readdress(node, from, url, address) {
    const { end } = span(node);
    const start = text.indexOf(url, from);
    if (start < 0 || start + url.length > end) errors.push(`${at(node)}: write the address of this link without escapes: ${url}`);
    else edits.push({ start, end: start + url.length, text: address });
  }

  /** "hub.md" is a good name for a link in the repo; on the site the page has a title. */
  function nameByTitle(node) {
    const [path] = node.url.split('#');
    const found = path && !/^[a-z][a-z0-9+.-]*:/i.test(path) ? resolve(posix.join(posix.dirname(file), decodeURIComponent(path))) : null;
    const [word] = node.children;
    if (!found?.title || (word?.type !== 'text' && word?.type !== 'inlineCode')) return;
    const { start, end } = span(word);
    for (const name of [`docs/guide/${posix.basename(path)}`, `docs/${posix.basename(path)}`, path, posix.basename(path)]) {
      if (!word.value.startsWith(name)) continue;
      // Code loses its marks with its file name.
      if (word.type === 'text') edits.push({ start, end: start + name.length, text: escapeHtml(found.title) });
      else if (word.value === name) edits.push({ start, end, text: escapeHtml(found.title) });
      return;
    }
  }

  const filmOf = (node) => (node.type === 'link' ? FILM.exec(node.url) : null);
  const isSpace = (node) => node.type === 'break' || (node.type === 'text' && !node.value.trim());

  visit(tree, (node) => {
    if (node === heading || node === languageLine) return 'skip';

    if (node.type === 'paragraph' && node.children.some(filmOf) && node.children.every((child) => filmOf(child) || isSpace(child))) {
      const html = node.children.filter(filmOf).map((link) => {
        const [, filmLang, name] = filmOf(link);
        const caption = plainText(link).replace(/^Film:\s*/, '').trim();
        const size = film(filmLang, name);
        if (filmLang !== lang) errors.push(`${at(link)}: the film ${filmLang}/${name} is in another language than the page`);
        if (!caption) errors.push(`${at(link)}: the film ${name} has no caption`);
        if (!size) (allowMissingFilms ? notes : errors).push(`${at(link)}: the film ${filmLang}/${name}.mp4 or its still picture is missing`);
        films.push({ name, caption });
        return filmHtml({ name, lang: filmLang, caption, base, size });
      });
      edits.push({ ...span(node), text: html.join('') });
      return 'skip';
    }

    if (node.type === 'link') {
      if (node.url.startsWith(`${SITE}films/`) && node.url !== `${SITE}films/`) {
        errors.push(`${at(node)}: a film must stand on a line of its own, as [Film: …](${SITE}films/${lang}/<name>.mp4)`);
        return 'skip';
      }
      const { start, end } = span(node);
      if (text[start] !== '[') return; // an address written out, not a link between files
      const address = newAddress(node.url, node);
      const inner = node.children.length ? { start: span(node.children[0]).start, end: span(node.children.at(-1)).end } : { start: start + 1, end: start + 1 };
      if (address === undefined) edits.push({ start, end: inner.start, text: '' }, { start: inner.end, end, text: '' });
      else if (address !== null) {
        readdress(node, inner.end, node.url, address);
        nameByTitle(node);
      }
    } else if (node.type === 'definition') {
      const address = newAddress(node.url, node);
      if (address === undefined) errors.push(`${at(node)}: a link to a page that is not written yet must stand in the text itself`);
      else if (address !== null) readdress(node, text.indexOf(']:', span(node).start), node.url, address);
    } else if (node.type === 'image') {
      if (/^[a-z][a-z0-9+.-]*:|^\/\//i.test(node.url)) {
        errors.push(`${at(node)}: the picture ${node.url} would be loaded from another server`);
        return;
      }
      const address = image(posix.join(posix.dirname(file), decodeURIComponent(node.url)));
      if (!address) errors.push(`${at(node)}: the picture ${node.url} does not exist`);
      else readdress(node, span(node).start + text.slice(span(node).start, span(node).end).lastIndexOf(']('), node.url, address);
    }
  });

  const opening = tree.children.find((node) => node.type === 'paragraph' && node !== languageLine && !node.children.some(filmOf));
  return {
    title,
    titleAnchor,
    description: opening ? firstSentences(plainText(opening)) : '',
    body: replaceIn(text, edits).trimStart(),
    films,
    errors,
    notes,
  };
}
