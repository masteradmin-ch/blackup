// The theme of the window: <html data-theme> is always the resolved one, so
// the style sheet needs a single dark block.
import type { Theme } from './ipc';

let stop = () => {};

/** Shows the theme; 'system' follows the desktop until the next call. */
export function applyTheme(theme: Theme): void {
  stop();
  stop = () => {};
  const show = (dark: boolean) => { document.documentElement.dataset.theme = dark ? 'dark' : 'light'; };
  if (theme !== 'system' || typeof matchMedia === 'undefined') {
    show(theme === 'dark');
    return;
  }
  const query = matchMedia('(prefers-color-scheme: dark)');
  const follow = () => show(query.matches);
  query.addEventListener('change', follow);
  stop = () => query.removeEventListener('change', follow);
  follow();
}
