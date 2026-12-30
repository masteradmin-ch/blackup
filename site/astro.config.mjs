import { fileURLToPath } from 'node:url';
import { satteri } from '@astrojs/markdown-satteri';
import starlight from '@astrojs/starlight';
import { defineConfig } from 'astro/config';
import { checkSite } from './lib/check.mjs';
import { buildContent } from './lib/content.mjs';
import { chapters, homeFilm } from './pages.mjs';

// Where the site will lie. Empty counts as not set, as a workflow hands over empty values.
const origin = process.env.SITE_URL || 'https://blackup.app';
const base = `/${process.env.SITE_BASE ?? ''}/`.replace(/\/+/g, '/');
const yes = (name) => ['1', 'true'].includes(process.env[name] ?? '');

const repo = fileURLToPath(new URL('..', import.meta.url));
const options = {
  repo,
  site: fileURLToPath(new URL('.', import.meta.url)),
  films: process.env.SITE_FILMS || fileURLToPath(new URL('films', import.meta.url)),
  base,
  chapters,
  homeFilm,
  // Only while the films and the text are still being made.
  allowMissingFilms: yes('SITE_ALLOW_MISSING_FILMS'),
  allowMissingPages: yes('SITE_ALLOW_MISSING_PAGES'),
};

const content = await buildContent(options);
if (content.missing.length) console.log(`Pages that do not exist yet and are left out (${content.missing.length}):\n  ${content.missing.join('\n  ')}`);
if (content.notes.length) console.log(`Notes:\n  ${content.notes.join('\n  ')}`);

/** Follows the docs while the dev server runs, and looks at the finished site after a build. */
const docs = {
  name: 'blackup-docs',
  hooks: {
    'astro:server:setup': ({ server, logger }) => {
      const folder = fileURLToPath(new URL('../docs', import.meta.url));
      server.watcher.add(folder);
      server.watcher.on('all', async (_event, file) => {
        if (!file.startsWith(folder)) return;
        try {
          await buildContent(options);
        } catch (error) {
          logger.error(error.message);
        }
      });
    },
    'astro:build:done': ({ dir, logger }) => {
      const errors = checkSite(fileURLToPath(dir), { origin, base });
      if (errors.length) throw new Error(`the finished site is not right:\n  ${errors.join('\n  ')}`);
      logger.info('every link leads somewhere, and nothing is loaded from other servers');
    },
  },
};

export default defineConfig({
  site: origin,
  base,
  trailingSlash: 'always',
  // The docs quote labels and options letter by letter: no curly quotes, no dash made of --.
  markdown: { processor: satteri({ features: { smartPunctuation: false } }) },
  devToolbar: { enabled: false },
  vite: { server: { fs: { allow: ['..'] } } },
  integrations: [
    starlight({
      title: 'blackup',
      disable404Route: true, // src/pages/404.astro
      favicon: '/favicon.svg',
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/masteradmin-ch/blackup' }],
      defaultLocale: 'root',
      locales: { root: { label: 'English', lang: 'en' }, de: { label: 'Deutsch', lang: 'de' } },
      sidebar: [
        ...content.chapters.map((chapter, index) => ({
          label: chapter.en,
          translations: { de: chapter.de },
          collapsed: index > 0,
          items: chapter.pages.map((page) => page.slug),
        })),
        { label: 'All films', translations: { de: 'Alle Filme' }, link: '/films/' },
      ],
      customCss: ['./src/styles/site.css'],
      components: {
        SiteTitle: './src/components/SiteTitle.astro',
        Head: './src/components/Head.astro',
        Hero: './src/components/NoHero.astro',
      },
      expressiveCode: {
        defaultProps: { frame: 'none' },
        themes: ['github-dark-default', 'github-light-default'],
        styleOverrides: {
          borderRadius: '2px',
          borderColor: 'var(--line)',
          codeBackground: 'var(--panel)',
          codeFontSize: '0.875rem',
          frames: { shadowColor: 'transparent', tooltipSuccessBackground: 'var(--acc)', tooltipSuccessForeground: 'var(--accfg)' },
        },
      },
    }),
    docs,
  ],
});
