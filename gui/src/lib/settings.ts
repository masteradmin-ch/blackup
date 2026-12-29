// Saving gui.json. The shell only takes the whole object, so each change is
// made on what is saved at that moment, one after the other: nobody writes
// back an old copy of someone else's field.
import { ipc, type DeviceIcon, type GuiSettings } from './ipc';

const MAX_ICONS = 200; // MAX_DEVICE_ICONS in settings.rs, which would drop any beyond it

let last: Promise<unknown> = Promise.resolve();

const listeners = new Set<(s: GuiSettings) => void>();

/** Told about every save, so that two fields for one setting do not drift apart. Returns how to stop. */
export function onSettingsSaved(tell: (s: GuiSettings) => void): () => void {
  listeners.add(tell);
  return () => void listeners.delete(tell);
}

/** Resolves to what is saved now. */
export function changeSettings(change: Partial<GuiSettings> | ((s: GuiSettings) => Partial<GuiSettings>)): Promise<GuiSettings> {
  const mine = last.then(async () => {
    const s = await ipc.getSettings();
    const next = { ...s, ...(typeof change === 'function' ? change(s) : change) };
    await ipc.setSettings(next);
    for (const tell of listeners) tell(next);
    return next;
  });
  last = mine.catch(() => {});
  return mine;
}

/** shown: the devices on the board. The others' icons go when there are too many. */
export function pickIcon(device: string, icon: DeviceIcon, shown: string[]): Promise<GuiSettings> {
  return changeSettings((s) => {
    const all = { ...s.device_icons, [device]: icon };
    if (Object.keys(all).length <= MAX_ICONS) return { device_icons: all };
    return { device_icons: Object.fromEntries(Object.entries(all).filter(([id]) => shown.includes(id) || id === device)) };
  });
}
