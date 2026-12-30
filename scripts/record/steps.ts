// What several scenes do.
import type { Locator } from 'playwright-core';
import type { Scene, Stage } from './scene.ts';
import { daysAgo, OFFER, write, type World } from './world.ts';

/** A row in the list of the explorer. */
export const row = ({ at }: Stage, name: string): Locator => at('file-row').filter({ hasText: name }).first();

/** The table on the overview shows every pool on every device as up to date. */
export async function allFine({ page, text }: Stage, cells: number): Promise<void> {
  const fine = page.locator('[data-testid^="pool-row-"] td').filter({ has: text('board.ok') });
  while ((await fine.count()) < cells) await page.waitForTimeout(100);
}

/** The window has noticed that something waits for an answer in the pool: the daemon counts once a minute. */
export const needsYou = ({ at, words }: Stage): Promise<void> => at('pool-detail').filter({ hasText: words('overall.problem') }).waitFor({ timeout: 90_000 });

/** Opens the history of a file from the list. */
export async function openHistory(s: Stage, name: string): Promise<Locator> {
  await s.camera.click(row(s, name).getByTestId('file-history'));
  await s.camera.until('the history opens', s.at('history-entry').nth(1));
  await s.camera.hold(0.8);
  return s.at('history-entry');
}

/** Says yes to the question. */
export async function confirm(s: Stage, read: number): Promise<void> {
  await s.camera.until('the question', s.at('confirm-ok'));
  await s.camera.hold(read);
  await s.camera.click(s.at('confirm-ok'));
}

export const NEW_OFFER = OFFER.replace('larch', 'oak').replace('8400', '9150');
/** offer.md was changed on the laptop and on the desktop while they could not reach each other. */
export const twoOffers = (w: World): Promise<void> =>
  w.apart('Documents', 1, () => {
    write(w.folder(w.laptop, 'Documents'), { path: 'offer.md', text: OFFER.replace('8400', '8200'), at: daysAgo(1, 9, 12) });
    write(w.folder(w.desktop, 'Documents'), { path: 'offer.md', text: NEW_OFFER, at: daysAgo(1, 10, 47) });
  });

export const explorerOf = (w: World): string => `#/pool/${w.id('Documents')}/versions`;
export const pageOf = (pool: string, tab = '') => (w: World): string => `#/pool/${w.id(pool)}${tab}`;
export type { Scene };
