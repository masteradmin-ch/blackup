// The only module that talks to Tauri. Everything else goes through `ipc`,
// which tests replace with a FakeIpc via setIpc.
import { invoke, Channel } from '@tauri-apps/api/core';
import { listen } from '@tauri-apps/api/event';
import { open } from '@tauri-apps/plugin-dialog';
import { readText, writeText } from '@tauri-apps/plugin-clipboard-manager';
import type { WatchEvent } from './gen/model';
import type { PauseChoice } from './pause';

/** The code of an IpcError from the shell: the daemon's answer is over the limit. As in forward.rs. */
export const ANSWER_TOO_LARGE = 'answer_too_large';

/** The codes of openKeptFolder's errors. As in kept.rs. */
export const FOLDER_GONE = 'folder_gone';
export const FOLDER_REFUSED = 'folder_refused';

export type Method = 'GET' | 'POST' | 'PUT' | 'DELETE';
export type TrayState = 'ok' | 'syncing' | 'problem' | 'down' | 'paused';
/**
 * Why the watch stream is down (Rust watch::DownReason, same order; the Rust
 * test down_reasons_match_the_ui_list reads this line). The banner translates it.
 */
export const DOWN_REASONS = ['no_answer', 'unreachable', 'busy', 'error', 'silent', 'closed', 'broken'] as const;
export type DownReason = (typeof DOWN_REASONS)[number];
export type WatchMsg =
  | { type: 'connecting' }
  | { type: 'event'; event: WatchEvent }
  // reason: the shell's technical detail (English); only code is shown
  | { type: 'down'; code: DownReason; reason: string };
export type TrayEvent = { kind: 'open' } | { kind: 'pool'; id: string } | { kind: 'start-daemon' }
  | { kind: 'pause'; choice: PauseChoice } | { kind: 'resume' };

export interface TrayTexts {
  open: string; pools: string; start_daemon: string; quit: string;
  pause: string; pause_hour: string; pause_morning: string; pause_open: string; resume: string;
}
export type Theme = 'system' | 'light' | 'dark';
export type DeviceIcon = 'laptop' | 'desktop' | 'server';
export interface GuiSettings {
  blackup_path: string;
  autostart: boolean;
  notify_alarms: boolean;
  notify_conflicts: boolean;
  language: string; // 'system' or a language code
  theme: Theme;
  device_icons: Record<string, DeviceIcon>; // by device ID, only what the user picked
}
export interface GuiState { notified_alarms: string[]; notified_conflicts: string[]; notified_update?: string }
/** One line of `blackup update --json`. "done" or "failed" is always the last. */
export interface UpdateStep { step: string; text: string; from?: string; to?: string; daemon?: string; code?: string }
export interface AppInfo { version: string; hidden: boolean; system_locale: string }
/** What a rejected command carries (Rust ApiErr). */
export interface IpcError { kind: string; message: string; code: string | null }
export interface ApiResponse { status: number; body: unknown; notes: string[] }

export interface Ipc {
  api(method: Method, path: string, body?: unknown): Promise<ApiResponse>;
  watch(onMsg: (m: WatchMsg) => void): Promise<void>;
  /** canPause: the menu has "Pause" or, while paused, "Resume". */
  setTray(state: TrayState, tooltip: string, texts: TrayTexts, pools: { id: string; label: string }[], canPause: boolean): Promise<void>;
  notify(title: string, body: string): Promise<void>;
  startDaemon(): Promise<'systemd' | 'spawn'>;
  /** False if an update runs already; the steps come through onUpdate. */
  runUpdate(): Promise<boolean>;
  onUpdate(cb: (s: UpdateStep) => void): Promise<() => void>;
  restartWindow(): Promise<void>;
  getSettings(): Promise<GuiSettings>;
  setSettings(s: GuiSettings): Promise<void>;
  getState(): Promise<GuiState>;
  setState(s: GuiState): Promise<void>;
  appInfo(): Promise<AppInfo>;
  /** Of this device itself, not of a mouse. */
  hasBattery(): Promise<boolean>;
  pickFolder(): Promise<string | null>;
  /** The first free path for `name` (no path itself) in the folder `dir`, or in Downloads; null without that. Creates nothing. */
  downloadTarget(name: string, dir?: string): Promise<string | null>;
  /** Shows a folder with ignored files that were kept (alarmFolder) in the file manager; any other is refused. The error's code is FOLDER_GONE, FOLDER_REFUSED or null. */
  openKeptFolder(path: string): Promise<void>;
  writeClipboard(text: string): Promise<void>;
  readClipboard(): Promise<string>;
  onTray(cb: (e: TrayEvent) => void): Promise<() => void>;
}

const real: Ipc = {
  api: (method, path, body) => invoke<ApiResponse>('api', { method, path, body: body ?? null }),
  watch: async (onMsg) => {
    const ch = new Channel<WatchMsg>();
    ch.onmessage = onMsg;
    await invoke('watch_subscribe', { onEvent: ch });
  },
  setTray: (state, tooltip, texts, pools, canPause) => invoke('set_tray', { state, tooltip, texts, pools, canPause }),
  notify: (title, body) => invoke('notify', { title, body }),
  startDaemon: () => invoke<'systemd' | 'spawn'>('start_daemon'),
  runUpdate: () => invoke<boolean>('run_update'),
  onUpdate: (cb) => listen<UpdateStep>('update-progress', (e) => cb(e.payload)),
  restartWindow: () => invoke('restart_window'),
  getSettings: () => invoke<GuiSettings>('get_settings'),
  setSettings: (s) => invoke('set_settings', { s }),
  getState: () => invoke<GuiState>('get_state'),
  setState: (s) => invoke('set_state', { s }),
  appInfo: () => invoke<AppInfo>('app_info'),
  hasBattery: () => invoke<boolean>('has_battery'),
  pickFolder: async () => {
    const picked = await open({ directory: true, multiple: false });
    return typeof picked === 'string' ? picked : null;
  },
  downloadTarget: (name, dir) => invoke<string | null>('download_target', { name, dir: dir ?? null }),
  openKeptFolder: (path) => invoke('open_kept_folder', { path }),
  writeClipboard: (text) => writeText(text),
  readClipboard: () => readText(),
  onTray: async (cb) => {
    const offs = await Promise.all([
      listen('tray://open', () => cb({ kind: 'open' })),
      listen<string>('tray://pool', (e) => cb({ kind: 'pool', id: e.payload })),
      listen('tray://start-daemon', () => cb({ kind: 'start-daemon' })),
      listen<PauseChoice>('tray://pause', (e) => cb({ kind: 'pause', choice: e.payload })),
      listen('tray://resume', () => cb({ kind: 'resume' })),
    ]);
    return () => offs.forEach((off) => off());
  },
};

export let ipc: Ipc = real;

export function setIpc(fake: Ipc): void {
  ipc = fake;
}
