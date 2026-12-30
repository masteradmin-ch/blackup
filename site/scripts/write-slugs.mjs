// Writes SLUGS.md, the list for those who write the pages, from pages.mjs.
import { writeFileSync } from 'node:fs';
import { chapters } from '../pages.mjs';

const lines = [
  '# Slugs of the pages',
  '',
  'Written from `pages.mjs` with `npm run slugs`; change it there. A page is `docs/guide/<slug>.md` and `docs/guide/<slug>.de.md`.',
  'In the text, link to the file next to it: `[Pause](pause.md)`, in the German text `[Pause](pause.de.md)`.',
  'The home page and the page "All films" belong to the site itself (`site/src/`).',
];
for (const chapter of chapters) {
  lines.push('', `## ${chapter.en} / ${chapter.de}`, '', '| Page | Slug | File |', '|---|---|---|');
  for (const page of chapter.pages) {
    lines.push(`| ${page.topic} | \`${page.slug}\` | \`${page.source ?? `docs/guide/${page.slug}`}.md\` |`);
  }
}
writeFileSync(new URL('../SLUGS.md', import.meta.url), lines.join('\n') + '\n');
