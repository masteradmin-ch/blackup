// Checks the finished site: every link and anchor leads somewhere, and no page loads anything from
// another server.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import { parse } from 'parse5';

function elements(node, found = []) {
  for (const child of node.childNodes ?? []) {
    if (child.tagName) found.push({ tag: child.tagName, ...Object.fromEntries(child.attrs.map(({ name, value }) => [name, value])) });
    elements(child, found);
  }
  if (node.content) elements(node.content, found);
  return found;
}

/** The addresses the browser loads by itself, and the picture a chat shows next to a link. */
function loaded(element) {
  const { tag, src, srcset, poster, href, rel = '' } = element;
  const list = [src, poster, element.property === 'og:image' ? element.content : undefined, tag === 'image' || tag === 'use' ? href : undefined];
  if (srcset) list.push(...srcset.split(',').map((part) => part.trim().split(/\s+/)[0]));
  if (tag === 'link' && /stylesheet|icon|preload|prefetch|preconnect|manifest/.test(rel)) list.push(href);
  return list.filter(Boolean);
}

const cssAddresses = (css) => [...css.matchAll(/url\(\s*["']?([^"')]+)|@import\s+["']([^"']+)/g)].map((match) => match[1] ?? match[2]);

/** dist: folder of the finished site. origin and base: where it will lie. Returns the list of what is wrong. */
export function checkSite(dist, { origin, base }) {
  const errors = [];
  const files = readdirSync(dist, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name));
  const pages = new Map(files.filter((file) => file.endsWith('.html')).map((file) => [file, elements(parse(readFileSync(file, 'utf8')))]));
  const anchors = new Map([...pages].map(([file, list]) => [file, new Set(list.flatMap((element) => [element.id, element.tag === 'a' ? element.name : undefined]).filter(Boolean))]));

  /** The file an address leads to; null if there is none, undefined if it is not on this site. */
  function target(address, page) {
    const here = new URL(base + relative(dist, page).replace(/index\.html$/, ''), origin);
    const url = new URL(address, here);
    if (url.origin !== here.origin || !['http:', 'https:'].includes(url.protocol)) return undefined;
    if (!url.pathname.startsWith(base)) return { file: null, url };
    let file = join(dist, decodeURIComponent(url.pathname.slice(base.length)));
    if (existsSync(file) && statSync(file).isDirectory()) file = url.pathname.endsWith('/') ? join(file, 'index.html') : '';
    return { file: file && existsSync(file) ? file : null, url };
  }

  for (const [page, list] of pages) {
    const name = relative(dist, page);
    for (const element of list) {
      for (const address of loaded(element)) {
        if (address.startsWith('data:')) continue;
        const found = target(address, page);
        if (!found) errors.push(`${name}: loads ${address} from another server`);
        else if (!found.file) errors.push(`${name}: ${address} does not exist`);
      }
      for (const address of cssAddresses(element.style ?? '')) if (/^(https?:)?\/\//.test(address)) errors.push(`${name}: loads ${address} from another server`);
      if (element.tag !== 'a' || element.href === undefined) continue;
      const found = target(element.href, page);
      if (!found) continue;
      const anchor = decodeURIComponent(found.url.hash.slice(1));
      if (!found.file) errors.push(`${name}: broken link to ${element.href}`);
      else if (anchor && !anchors.get(found.file)?.has(anchor)) errors.push(`${name}: no anchor #${anchor} behind ${element.href}`);
    }
  }
  for (const file of files.filter((file) => file.endsWith('.css'))) {
    for (const address of cssAddresses(readFileSync(file, 'utf8'))) {
      if (/^(https?:)?\/\//.test(address)) errors.push(`${relative(dist, file)}: loads ${address} from another server`);
    }
  }
  return [...new Set(errors)];
}
