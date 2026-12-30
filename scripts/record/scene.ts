import type { Locator, Page } from 'playwright-core';
import type { Camera } from './camera.ts';
import type { Shell } from './shell.ts';
import type { World } from './world.ts';

export type Lang = 'en' | 'de';
export interface Look { theme: 'light' | 'dark'; lang: Lang }

export interface Stage {
  page: Page;
  camera: Camera;
  world: World;
  shell: Shell;
  /** The text of the window with this key (gui/src/lib/i18n). */
  words(key: string, params?: Record<string, string | number>): string;
  /** An element by its data-testid, so that a scene does not depend on the language. */
  at(testid: string): Locator;
  /** A button by its text, for what has no data-testid. */
  button(key: string): Locator;
  /** This text, wherever it is seen. */
  text(key: string, params?: Record<string, string | number>): Locator;
}

/** One film. What has to be there before it begins is waited for in ready; play is what is seen. */
export interface Scene {
  title: Record<Lang, string>;
  /** "home": pools, backups and a hub. "new": three devices that have no pool yet. */
  world?: 'home' | 'new';
  /** The device whose window is seen. */
  window?: 'laptop' | 'desktop';
  /** Nothing of the world is another after the film, so that other scenes can use it too. */
  keeps?: true;
  /** How the window looks at the start, if it matters to the scene. */
  look?: Partial<Look>;
  /** What this scene needs besides, before its window opens. */
  prepare?(world: World): Promise<void> | void;
  /** The page of the window that it begins on. */
  from(world: World): string;
  ready(stage: Stage): Promise<void>;
  play(stage: Stage): Promise<void>;
}
