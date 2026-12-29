import { expect } from 'vitest';

/** WebKitGTK leaves a span that is a flex item of a banner out of the accessibility tree; p and strong are in it. */
export function expectReadableBanners() {
  const banners = [...document.querySelectorAll('.banner')];
  expect(banners).not.toHaveLength(0);
  for (const b of banners) expect([...b.children].filter((c) => c.tagName === 'SPAN').map((c) => c.textContent)).toEqual([]);
}
