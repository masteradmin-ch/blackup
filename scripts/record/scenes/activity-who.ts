// Who changed the invoices, and when?
import { pageOf } from '../steps.ts';
import { write } from '../world.ts';
import type { Scene } from '../scene.ts';

export default {
  title: { en: 'Who changed it?', de: 'Wer hat das geändert?' },
  keeps: true,
  prepare: async (w) => {
    const change = async (n: typeof w.laptop, path: string, size: number) => {
      write(w.folder(n, 'Documents'), { path, size, at: new Date() });
      await new Promise((r) => setTimeout(r, 2500));
      await w.synced('Documents');
    };
    await change(w.desktop, 'Invoices/2026-12 Phone.pdf', 88_000);
    await change(w.laptop, 'offer.md', 700);
    await change(w.laptop, 'Invoices/2026-12 Electricity.pdf', 97_600);
    await change(w.desktop, 'Garden house/Seeds.txt', 1_300);
    await change(w.server, 'Invoices/2026-11 Electricity.pdf', 97_300);
    await change(w.desktop, 'Invoices/2026-12 Phone.pdf', 88_900);
    await change(w.laptop, 'packing-list.txt', 620);
  },
  from: pageOf('Documents', '/activity'),
  ready: ({ page }) => page.getByRole('row').filter({ hasText: 'packing-list.txt' }).or(page.getByRole('listitem').filter({ hasText: 'packing-list.txt' })).first().waitFor(),
  play: async ({ camera, page, button }) => {
    await camera.hold(1.2);
    await camera.type(page.locator('#fpath'), 'Invoices/');
    await camera.click(button('history.apply'));
    await camera.hold(1);
    await camera.moveTo(page.getByText('2026-12 Phone.pdf').first());
    await camera.hold(2);
  },
} satisfies Scene;
