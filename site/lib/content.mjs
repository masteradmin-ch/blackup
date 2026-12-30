// Builds the content of the site from the files of the repo: the pages, the films and the lists that
// the navigation and the page "All films" are made of.
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync, copyFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import GithubSlugger from 'github-slugger';
import sharp from 'sharp';
import { convert } from './convert.mjs';

const GITHUB = 'https://github.com/masteradmin-ch/blackup';
const LANGS = ['en', 'de'];
const fileOf = (page, lang) => `${page.source}${lang === 'en' ? '' : `.${lang}`}.md`;

/** All files below a folder, as paths relative to it. */
const filesBelow = (folder) =>
  existsSync(folder)
    ? readdirSync(folder, { recursive: true, withFileTypes: true })
        .filter((entry) => entry.isFile())
        .map((entry) => relative(folder, join(entry.parentPath, entry.name)))
    : [];

/** Makes the folder hold exactly these files. Leaves alone what is right already, so that the dev server reloads little. */
function fill(folder, contents) {
  for (const name of filesBelow(folder)) if (!contents.has(name)) rmSync(join(folder, name));
  for (const [name, content] of contents) {
    const target = join(folder, name);
    if (existsSync(target) && readFileSync(target, 'utf8') === content) continue;
    mkdirSync(dirname(target), { recursive: true });
    writeFileSync(target, content);
  }
}

/** name -> size of the still picture, for every film that has both files; one map per language. */
async function filmsIn(folder) {
  const result = {};
  for (const lang of LANGS) {
    const files = new Set(filesBelow(join(folder, lang)));
    result[lang] = new Map();
    for (const file of files) {
      const name = file.replace(/\.mp4$/, '');
      if (name === file || !files.has(`${name}.jpg`)) continue;
      const { width, height } = await sharp(join(folder, lang, `${name}.jpg`)).metadata();
      result[lang].set(name, { width, height });
    }
  }
  return result;
}

/**
 * repo: folder of the repo. site: folder of the site, which receives src/content/docs, src/generated and
 * public/films. films: folder with <lang>/<name>.mp4 and .jpg. base: path the site lies under.
 * homeFilm: the film of the home page.
 * Returns { chapters, missing, notes }: the chapters with the pages that exist, those that do not, and
 * what else is worth telling. Throws one error that names everything that is wrong.
 */
export async function buildContent({ repo, site, films, base, chapters, homeFilm, allowMissingFilms = false, allowMissingPages = false }) {
  const errors = [];
  const notes = [];
  const missing = [];
  const pages = chapters.flatMap((chapter) => chapter.pages.map((page) => ({ chapter, source: `docs/guide/${page.slug}`, ...page })));

  const known = new Map();
  for (const page of pages) for (const lang of LANGS) known.set(fileOf(page, lang), { page, lang });

  for (const folder of ['docs', 'docs/guide']) {
    if (!existsSync(join(repo, folder))) continue;
    for (const name of readdirSync(join(repo, folder))) {
      if (name.endsWith('.md') && !known.has(`${folder}/${name}`)) errors.push(`${folder}/${name} is missing in the navigation, site/pages.mjs`);
    }
  }

  const exists = (file) => existsSync(join(repo, file));
  const titleOf = (file) => (/^# +(.*)$/m.exec(readFileSync(join(repo, file), 'utf8'))?.[1] ?? '').replaceAll('`', '').trim();

  const resolve = (path) => {
    const found = known.get(path);
    if (found) {
      if (!exists(path)) return { planned: true };
      const title = titleOf(path);
      return { page: found.page.slug, lang: found.lang, title, titleAnchor: new GithubSlugger().slug(title) };
    }
    if (path.startsWith('..') || !exists(path)) return null;
    return { address: `${GITHUB}/${statSync(join(repo, path)).isDirectory() ? 'tree' : 'blob'}/main/${path}` };
  };

  const available = await filmsIn(films);
  const contents = new Map();
  const written = new Map(); // slug -> { en, de }

  for (const page of pages) {
    if (!exists(fileOf(page, 'en'))) {
      if (exists(fileOf(page, 'de'))) errors.push(`${fileOf(page, 'de')} has no English page next to it`);
      else missing.push(page.slug);
      continue;
    }
    written.set(page.slug, {});
    for (const lang of LANGS) {
      const file = fileOf(page, lang);
      if (!exists(file)) {
        notes.push(`${file} does not exist yet, the German page shows the English text`);
        continue;
      }
      const target = `${lang === 'en' ? '' : `${lang}/`}${page.slug}.md`;
      const result = convert(readFileSync(join(repo, file), 'utf8'), {
        file,
        lang,
        base,
        resolve,
        image: (path) => (exists(path) ? relative(dirname(join(site, 'src/content/docs', target)), join(repo, path)) : null),
        film: (filmLang, name) => available[filmLang]?.get(name) ?? null,
        allowMissingFilms,
        allowMissingPages,
      });
      errors.push(...result.errors);
      notes.push(...result.notes);
      written.get(page.slug)[lang] = result;
      const head = { title: result.title, description: result.description, editUrl: `${GITHUB}/edit/main/${file}` };
      contents.set(target, `---\n${Object.entries(head).map(([key, value]) => `${key}: ${JSON.stringify(value)}\n`).join('')}---\n\n${result.body}`);
    }
  }

  // Every film once per language, with the first page that shows it.
  const filmList = Object.fromEntries(LANGS.map((lang) => {
    const list = new Map();
    for (const [slug, texts] of written) {
      const textLang = texts[lang] ? lang : 'en';
      for (const { name, caption } of texts[textLang].films) {
        if (list.has(name)) continue;
        const chapter = pages.find((page) => page.slug === slug).chapter[lang];
        list.set(name, { name, caption, slug, chapter, title: texts[textLang].title, lang: textLang, size: available[textLang].get(name) ?? null });
      }
    }
    return [lang, [...list.values()]];
  }));
  const home = Object.fromEntries(LANGS.map((lang) => [lang, available[lang].get(homeFilm) ?? null]));
  for (const lang of LANGS) {
    if (!home[lang]) (allowMissingFilms ? notes : errors).push(`home page: the film ${lang}/${homeFilm}.mp4 or its still picture is missing`);
    const used = new Set([homeFilm, ...filmList[lang].filter((film) => film.lang === lang).map((film) => film.name)]);
    for (const name of available[lang].keys()) if (!used.has(name)) notes.push(`the film ${lang}/${name} is on no page`);
  }

  const { version } = JSON.parse(readFileSync(join(repo, 'gui/package.json'), 'utf8'));
  // The home page shows the command of the page "install", so that it is written once.
  const installFile = written.has('install') ? fileOf(pages.find((page) => page.slug === 'install'), 'en') : null;
  const install = installFile ? [...readFileSync(join(repo, installFile), 'utf8').matchAll(/^```bash\n([^`]*)^```$/gm)].map((match) => match[1].trim()).find((code) => /^curl .*\/install\.sh$/m.test(code)) : null;
  if (installFile && !install) errors.push(`${installFile}: no block with the command that downloads install.sh, which the home page shows`);

  if (errors.length) throw new Error(`the pages cannot be built:\n  ${errors.join('\n  ')}`);

  const titles = Object.fromEntries(LANGS.map((lang) => [lang, Object.fromEntries([...written].map(([slug, texts]) => [slug, (texts[lang] ?? texts.en).title]))]));
  fill(join(site, 'src/content/docs'), contents);
  fill(join(site, 'src/generated'), new Map([['site.json', JSON.stringify({ version, install, titles, home: { name: homeFilm, sizes: home }, films: filmList }, null, 2) + '\n']]));

  const filmTarget = join(site, 'public/films');
  const wanted = new Set(LANGS.flatMap((lang) => [...available[lang].keys()].flatMap((name) => [`${lang}/${name}.mp4`, `${lang}/${name}.jpg`])));
  for (const name of filesBelow(filmTarget)) if (!wanted.has(name)) rmSync(join(filmTarget, name));
  for (const name of wanted) {
    mkdirSync(dirname(join(filmTarget, name)), { recursive: true });
    copyFileSync(join(films, name), join(filmTarget, name));
  }

  return {
    chapters: chapters
      .map((chapter) => ({ ...chapter, pages: chapter.pages.filter((page) => written.has(page.slug)) }))
      .filter((chapter) => chapter.pages.length),
    missing,
    notes,
  };
}
