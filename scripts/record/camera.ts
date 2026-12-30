// Films a page picture by picture. The time in the film is counted in pictures and not by the clock: the
// pointer moves by the same step in each of them, however long the machine takes for one. Only while the
// product works does the film follow the clock, up to a limit (see until).
import { linkSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { Locator, Page } from 'playwright-core';

export const FPS = 30;
const RING = 14; // pictures that the ring around a click is seen
/** Seconds that the film shows of a wait. The rest is cut and reported. */
const LONGEST_WAIT = 1.5;

/** Pointer and ring, above everything else on the page. The page itself has no part in them. */
function putPointer(): void {
  const box = document.createElement('div');
  box.id = 'film-pointer';
  box.popover = 'manual'; // the only way to be above a dialog
  box.style.cssText = 'position:fixed;inset:0;margin:0;padding:0;border:0;width:100vw;height:100vh;max-width:none;max-height:none;background:none;overflow:hidden;pointer-events:none';
  box.innerHTML = `
    <svg width="60" height="60" style="position:absolute;left:0;top:0;overflow:visible"><circle r="0" fill="none" stroke="#ff8a00" stroke-width="3.5"/></svg>
    <svg width="24" height="32" viewBox="0 0 24 32" style="position:absolute;left:0;top:0;overflow:visible;filter:drop-shadow(0 1.5px 2px rgb(0 0 0 / .45))">
      <path d="M2 2v21.5l5.2-4.7 3.5 8.2 4.2-1.8-3.5-8h7.2z" fill="#111" stroke="#fff" stroke-width="1.8" stroke-linejoin="round"/></svg>`;
  document.documentElement.append(box);
  box.showPopover();
}

function drawPointer(s: { x: number; y: number; down: boolean; ring: { x: number; y: number; t: number } | null; ms: number }): Promise<void> {
  const box = document.getElementById('film-pointer')!;
  // a dialog that has opened since is above it
  const dialogs = String(document.querySelectorAll('dialog[open]').length);
  if ((box.dataset.dialogs ?? '0') !== dialogs) {
    box.hidePopover();
    box.showPopover();
    box.dataset.dialogs = dialogs;
  }
  const [ring, arrow] = box.querySelectorAll('svg');
  arrow!.style.transform = `translate(${s.x - 2}px,${s.y - 2}px) scale(${s.down ? 0.86 : 1})`;
  arrow!.style.transformOrigin = '2px 2px';
  const circle = ring!.querySelector('circle')!;
  circle.setAttribute('r', String(s.ring ? 7 + 19 * (1 - (1 - s.ring.t) ** 2) : 0));
  circle.style.opacity = String(s.ring ? 1 - s.ring.t ** 2 : 0);
  if (s.ring) ring!.style.transform = `translate(${s.ring.x}px,${s.ring.y}px)`;
  for (const a of document.getAnimations()) { // they run by the time of the film
    a.pause();
    a.currentTime = s.ms;
  }
  return new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => r())));
}

/** The list of a <select>. The system draws it, not the page, so a film would lack it. */
function putList({ index, from }: { index: number; from: string }): { x: number; y: number }[] {
  const select = document.querySelector<HTMLSelectElement>(from)!;
  const at = select.getBoundingClientRect();
  const look = getComputedStyle(select);
  const list = document.createElement('div');
  list.id = 'film-list';
  const back = [look.backgroundColor, getComputedStyle(document.body).backgroundColor].find((c) => !/^rgba\(.*, 0\)$|transparent/.test(c))!;
  list.style.cssText = `position:absolute;left:${at.x}px;top:${at.bottom + 4}px;min-width:${at.width}px;box-sizing:border-box;padding:4px;border:1px solid ${look.borderColor};border-radius:8px;background:${back};color:${look.color};font:${look.font};box-shadow:0 6px 24px rgb(0 0 0 / .4)`;
  for (const o of select.options) {
    const row = document.createElement('div');
    row.textContent = o.label;
    row.style.cssText = 'padding:7px 12px;border-radius:5px;white-space:nowrap';
    if (o.selected) row.style.background = 'rgb(128 128 128 / .25)';
    list.append(row);
  }
  document.getElementById('film-pointer')!.prepend(list);
  if (list.getBoundingClientRect().bottom > innerHeight) { // no room below
    list.style.top = '';
    list.style.bottom = `${innerHeight - at.top + 4}px`;
  }
  const r = list.children[index]!.getBoundingClientRect();
  return [{ x: r.x + Math.min(r.width / 2, 60), y: r.y + r.height * 0.6 }];
}

const ease = (t: number) => (t < 0.5 ? 4 * t ** 3 : 1 - (2 - 2 * t) ** 3 / 2);

export class Camera {
  pictures = 0;
  cuts: string[] = [];
  /** The picture that stands for the film; without one it is the last. */
  poster: number | null = null;
  #x: number;
  #y: number;
  #down = false;
  #clicked: { x: number; y: number; from: number } | null = null;
  #page: Page;
  #dir: string;

  /** dir: where the pictures go, numbered. */
  constructor(page: Page, dir: string, at: { x: number; y: number }) {
    mkdirSync(dir, { recursive: true });
    this.#page = page;
    this.#dir = dir;
    this.#x = at.x;
    this.#y = at.y;
  }
  async start(): Promise<void> {
    await this.#page.evaluate(putPointer);
    await this.#page.mouse.move(this.#x, this.#y);
  }

  /** The present picture says what the film is about. */
  still(): void {
    this.poster = this.pictures - 1;
  }
  /** The window was closed and opened again: goes on once it shows this. */
  async reopened(there: Locator): Promise<void> {
    await this.#page.waitForLoadState();
    await there.waitFor();
    await this.start();
    await this.hold(0.6);
  }
  file = (i: number) => join(this.#dir, `${String(i).padStart(5, '0')}.png`);

  #ringing = () => !!this.#clicked && this.pictures - this.#clicked.from < RING;

  /** Films n pictures in which nothing moves but the ring. */
  async #film(n = 1): Promise<void> {
    while (n > 0) {
      const at = this.#clicked;
      const ring = at && this.#ringing() ? { x: at.x, y: at.y, t: (this.pictures - at.from) / RING } : null;
      await this.#page.evaluate(drawPointer, { x: this.#x, y: this.#y, down: this.#down, ring, ms: (this.pictures * 1000) / FPS });
      const moves = ring || (await this.#page.evaluate(() => document.getAnimations().length > 0));
      const first = this.file(this.pictures);
      await this.#page.screenshot({ path: first });
      const same = moves ? 1 : n;
      for (let i = 1; i < same; i++) linkSync(first, this.file(this.pictures + i));
      this.pictures += same;
      n -= same;
    }
  }

  async hold(seconds: number): Promise<void> {
    if (await this.#page.evaluate((dir) => document.body.innerText.includes(dir), tmpdir())) throw new Error('the window shows a folder of the recording');
    await this.#film(Math.round(seconds * FPS));
  }

  /** Scrolls until the target is well in sight, if it is not or something covers it. */
  async bring(target: Locator): Promise<void> {
    const by = await target.evaluate((el) => {
      const r = el.getBoundingClientRect();
      const there = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
      if (r.top >= 0 && r.bottom <= innerHeight && there && (el.contains(there) || there.contains(el))) return 0;
      const foot = document.documentElement.style.scrollPaddingBottom; // the page says how much of its foot is covered
      const low = innerHeight - 24 - (parseFloat(foot) || 0);
      const want = r.bottom > low ? r.bottom - low : r.top < 24 ? r.top - 24 : 0;
      const page = document.documentElement;
      return Math.max(-page.scrollTop, Math.min(want, page.scrollHeight - innerHeight - page.scrollTop));
    });
    if (Math.abs(by) < 1) return;
    const from = await this.#page.evaluate(() => document.documentElement.scrollTop);
    const n = Math.round(12 + Math.abs(by) / 25);
    for (let i = 1; i <= n; i++) {
      await this.#page.evaluate((y) => { document.documentElement.scrollTop = y; }, from + by * ease(i / n));
      await this.#film();
    }
  }

  async #go(to: { x: number; y: number }): Promise<void> {
    const from = { x: this.#x, y: this.#y };
    const far = Math.hypot(to.x - from.x, to.y - from.y);
    const n = Math.round(FPS * Math.min(1.1, 0.35 + far / 900));
    for (let i = 1; i <= n && far > 1; i++) {
      const t = ease(i / n);
      const bow = Math.sin(Math.PI * t) * Math.sign(to.x - from.x) * 0.05; // a hand does not draw a straight line; it swings up, away from the edge
      this.#x = from.x + (to.x - from.x) * t + bow * (to.y - from.y);
      this.#y = from.y + (to.y - from.y) * t - bow * (to.x - from.x);
      await this.#page.mouse.move(this.#x, this.#y);
      await this.#film();
    }
  }

  /** Points at the target. */
  async moveTo(target: Locator): Promise<void> {
    await target.waitFor();
    await this.bring(target);
    const box = (await target.boundingBox())!;
    // not the middle of something wide, and with the tip of the arrow a little below the middle
    const to = { x: box.x + Math.min(box.width / 2, 70), y: box.y + box.height * 0.58 };
    await this.#go(to);
    const hit = await target.evaluate((el, [x, y]) => {
      const there = document.elementFromPoint(x!, y!);
      return !!there && (el.contains(there) || there.contains(el));
    }, [this.#x, this.#y]);
    if (!hit) throw new Error(`something covers ${target}`);
  }

  async click(target: Locator): Promise<void> {
    await this.moveTo(target);
    await this.hold(0.2);
    this.#clicked = { x: this.#x, y: this.#y, from: this.pictures };
    this.#down = true;
    await this.#page.mouse.down();
    await this.#film(3);
    this.#down = false;
    await this.#page.mouse.up();
    await this.#film(1);
  }

  /** The ring of a click that the page does not get. */
  async #show(): Promise<void> {
    await this.hold(0.2);
    this.#clicked = { x: this.#x, y: this.#y, from: this.pictures };
    this.#down = true;
    await this.#film(3);
    this.#down = false;
    await this.#film(1);
  }

  /** Picks an option of a <select>. */
  async choose(select: Locator, value: string): Promise<void> {
    await this.moveTo(select);
    await this.#show();
    const index = await select.evaluate((el, v) => {
      el.setAttribute('data-film', '');
      return [...(el as HTMLSelectElement).options].findIndex((o) => o.value === v);
    }, value);
    const [to] = await this.#page.evaluate(putList, { index, from: '[data-film]' });
    await this.hold(0.5);
    await this.#go(to!);
    await this.#page.evaluate((i) => {
      [...document.getElementById('film-list')!.children].forEach((r, n) => { (r as HTMLElement).style.background = n === i ? 'rgb(128 128 128 / .45)' : ''; });
    }, index);
    await this.#show();
    await this.#page.evaluate(() => document.getElementById('film-list')!.remove());
    await select.evaluate((el) => el.removeAttribute('data-film'));
    await select.selectOption(value);
    await this.#film();
  }

  /** Types into a field: in place of what is in it if replace is set, or behind that if after is. */
  async type(field: Locator, text: string, { replace = false, after = false } = {}): Promise<void> {
    await this.click(field);
    await this.hold(0.3);
    if (replace) {
      await field.selectText();
      await this.hold(0.4);
    }
    if (after) {
      await field.press('Control+End');
      await this.hold(0.4);
    }
    for (const c of text) {
      await (c === '\n' ? this.#page.keyboard.press('Enter') : this.#page.keyboard.type(c));
      await this.#film(text.length > 20 ? 2 : 3);
    }
    await this.hold(0.3);
  }

  /** What Ctrl+V does with a text that was copied on another device. */
  async paste(field: Locator, text: string): Promise<void> {
    await this.click(field);
    await this.hold(0.5);
    await this.#page.keyboard.insertText(text);
    await this.hold(0.6);
  }

  /**
   * Waits for the product and films it by the clock, for LONGEST_WAIT at most. While a ring is seen every
   * picture has to be taken, which is slower than the clock. What the film lacks of the wait is reported.
   */
  async until(what: string, there: Locator): Promise<void> {
    const begin = Date.now();
    const seconds = () => (Date.now() - begin) / 1000;
    let filmed = 0;
    while (!(await there.isVisible())) {
      if (seconds() > 90) throw new Error(`timed out: ${what}`);
      const due = Math.round(Math.min(seconds(), LONGEST_WAIT) * FPS) - filmed;
      if (due > 0) {
        const n = this.#ringing() ? 1 : due;
        await this.#film(n);
        filmed += n;
      } else await new Promise((r) => setTimeout(r, 20));
    }
    if (seconds() > filmed / FPS + 0.3) this.cuts.push(`${what}: ${seconds().toFixed(1)} s, of which the film shows ${(filmed / FPS).toFixed(1)} s`);
  }
}
