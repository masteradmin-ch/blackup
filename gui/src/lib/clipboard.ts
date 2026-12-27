import { ipc } from './ipc';

export const CLEAR_AFTER_MS = 60_000;

let timer: ReturnType<typeof setTimeout> | null = null;

/** Copies a secret (invite code) and clears it again after 60 s if it is still there (spec §5.3). */
export async function copySecret(text: string): Promise<void> {
  await ipc.writeClipboard(text);
  if (timer) clearTimeout(timer);
  timer = setTimeout(async () => {
    timer = null;
    try {
      if ((await ipc.readClipboard()) === text) await ipc.writeClipboard('');
    } catch {
      // clipboard not readable: nothing we can safely clear
    }
  }, CLEAR_AFTER_MS);
}
