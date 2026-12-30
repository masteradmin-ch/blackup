// Six files with two versions: keeps the version in use for all in one folder.
import { confirm, needsYou, pageOf } from '../steps.ts';
import { daysAgo, write } from '../world.ts';
import type { Scene } from '../scene.ts';

const FILES = ['Invoices/2026-09 Water.pdf', 'Invoices/2026-10 Electricity.pdf', 'Invoices/2026-11 Electricity.pdf', 'Invoices/2026-12 Phone.pdf', 'budget-2026.ods', 'offer.md'];

export default {
  title: { en: 'Solve many conflicts at once', de: 'Viele Konflikte auf einmal lösen' },
  prepare: (w) => w.apart('Documents', FILES.length, () => FILES.forEach((path, i) => {
    write(w.folder(w.laptop, 'Documents'), { path, size: 71_000 + i * 2300, at: daysAgo(1, 9, 10 + i) });
    write(w.folder(w.desktop, 'Documents'), { path, size: 71_400 + i * 2300, at: daysAgo(1, 11, 20 + i) });
  })),
  from: pageOf('Documents', '/conflicts'),
  ready: async (s) => {
    const { page } = s;
    await needsYou(s);
    while ((await page.locator('[data-testid^="conflict-file-"]').count()) < FILES.length) await page.waitForTimeout(100);
  },
  play: async (s) => {
    const { camera, at, page } = s;
    await camera.hold(1);
    await camera.type(at('conflicts-filter'), 'Invoices/');
    await camera.hold(0.6);
    camera.still();
    await camera.click(at('conflicts-keep-all'));
    await confirm(s, 1.2);
    await camera.until('it is done', at('conflicts-result'));
    await camera.hold(1);
    await camera.type(at('conflicts-filter'), '', { replace: true });
    await page.keyboard.press('Delete');
    await camera.hold(2);
  },
} satisfies Scene;
