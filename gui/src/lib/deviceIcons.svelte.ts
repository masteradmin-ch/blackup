import { deviceIcon } from './board';
import { ipc, type DeviceIcon } from './ipc';

/** The icons of the devices, for a component: guessed, or as picked in the board. */
export function deviceIcons() {
  let battery = $state(false);
  let chosen = $state.raw<Record<string, DeviceIcon>>({});
  let ready = $state(false);
  void Promise.allSettled([
    ipc.hasBattery().then((yes) => (battery = yes)),
    ipc.getSettings().then((s) => (chosen = s.device_icons ?? {})),
  ]).then(() => (ready = true));
  return {
    /** No icon before that, so that none changes in front of the user. */
    get ready() { return ready; },
    of: (d: Parameters<typeof deviceIcon>[0]): DeviceIcon => deviceIcon(d, chosen, battery),
    /** After another one was picked. */
    set(icons: Record<string, DeviceIcon>) { chosen = icons; },
  };
}
