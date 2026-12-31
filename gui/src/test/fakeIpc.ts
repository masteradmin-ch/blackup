import { vi, type MockInstance } from 'vitest';
import type {
  ApiResponse, AppInfo, GuiSettings, GuiState, Ipc, IpcError, Method, TrayEvent, TrayState, TrayTexts, UpdateStep, WatchMsg,
} from '../lib/ipc';

type Handler = (body: unknown, fullPath: string) => unknown;

/** In-memory Ipc: routes answer api calls, everything else is recorded. */
export class FakeIpc implements Ipc {
  calls: { method: Method; path: string; body?: unknown }[] = [];
  routes = new Map<string, Handler>();
  notesFor = new Map<string, string[]>();
  watchCb: ((m: WatchMsg) => void) | null = null;
  trayCb: ((e: TrayEvent) => void) | null = null;
  trays: { state: TrayState; tooltip: string; texts: TrayTexts; pools: { id: string; label: string }[]; canPause: boolean }[] = [];
  notified: { title: string; body: string }[] = [];
  settings: GuiSettings = {
    blackup_path: '/home/u/.local/bin/blackup', autostart: true, notify_alarms: true, notify_conflicts: true, language: 'system',
    theme: 'system', device_icons: {},
  };
  settingsWrites: GuiSettings[] = [];
  state: GuiState = { notified_alarms: [], notified_conflicts: [] };
  stateWrites: GuiState[] = [];
  info: AppInfo = { version: '0.4.0-test', hidden: false, system_locale: 'en-US' };
  clipboard = '';
  folder: string | null = '/home/u/data';
  downloads: string | null = '/home/u/Downloads';
  startResult: 'systemd' | 'spawn' = 'spawn';
  startError: IpcError | null = null;
  startCalls = 0;
  updateRuns = 0;
  updateError: IpcError | null = null;
  updateCb: ((s: UpdateStep) => void) | null = null;
  windowRestarts = 0;
  battery = false;
  openedFolders: string[] = [];
  openError: IpcError | null = null;

  on(method: Method, path: string, answer: unknown): this {
    this.routes.set(`${method} ${path}`, typeof answer === 'function' ? (answer as Handler) : () => structuredClone(answer));
    return this;
  }

  fail(method: Method, path: string, err: IpcError): this {
    this.routes.set(`${method} ${path}`, () => { throw err; });
    return this;
  }

  count(method: Method, path: string): number {
    return this.calls.filter((c) => c.method === method && c.path === path).length;
  }

  async api(method: Method, path: string, body?: unknown): Promise<ApiResponse> {
    this.calls.push({ method, path, body });
    // exact path first, then without the query string
    const h = this.routes.get(`${method} ${path}`) ?? this.routes.get(`${method} ${path.split('?')[0]}`);
    if (!h) throw { kind: 'not_found', message: `no fake route ${method} ${path}`, code: null } satisfies IpcError;
    const out = await h(body, path);
    return { status: 200, body: out, notes: this.notesFor.get(`${method} ${path}`) ?? [] };
  }

  async watch(onMsg: (m: WatchMsg) => void): Promise<void> { this.watchCb = onMsg; }
  emit(m: WatchMsg): void { this.watchCb?.(m); }

  async setTray(state: TrayState, tooltip: string, texts: TrayTexts, pools: { id: string; label: string }[], canPause: boolean): Promise<void> {
    this.trays.push({ state, tooltip, texts, pools, canPause });
  }
  async notify(title: string, body: string): Promise<void> { this.notified.push({ title, body }); }
  async startDaemon(): Promise<'systemd' | 'spawn'> {
    this.startCalls++;
    if (this.startError) throw this.startError;
    return this.startResult;
  }
  async runUpdate(): Promise<boolean> {
    if (this.updateError) throw this.updateError;
    this.updateRuns++;
    return true;
  }
  async onUpdate(cb: (s: UpdateStep) => void): Promise<() => void> {
    this.updateCb = cb;
    return () => { this.updateCb = null; };
  }
  update(step: string, text = '', over: Partial<UpdateStep> = {}): void { this.updateCb?.({ step, text, ...over }); }
  async restartWindow(): Promise<void> { this.windowRestarts++; }
  async getSettings(): Promise<GuiSettings> { return structuredClone(this.settings); }
  async setSettings(s: GuiSettings): Promise<void> { this.settings = structuredClone(s); this.settingsWrites.push(structuredClone(s)); }
  async getState(): Promise<GuiState> { return structuredClone(this.state); }
  async setState(s: GuiState): Promise<void> { this.state = structuredClone(s); this.stateWrites.push(structuredClone(s)); }
  async appInfo(): Promise<AppInfo> { return structuredClone(this.info); }
  async hasBattery(): Promise<boolean> { return this.battery; }
  async pickFolder(): Promise<string | null> { return this.folder; }
  async downloadTarget(name: string, dir = this.downloads): Promise<string | null> { return dir && `${dir}/${name}`; }
  async openKeptFolder(path: string): Promise<void> {
    if (this.openError) throw this.openError;
    this.openedFolders.push(path);
  }
  async writeClipboard(text: string): Promise<void> { this.clipboard = text; }
  async readClipboard(): Promise<string> { return this.clipboard; }
  async onTray(cb: (e: TrayEvent) => void): Promise<() => void> {
    this.trayCb = cb;
    return () => { this.trayCb = null; };
  }
  tray(e: TrayEvent): void { this.trayCb?.(e); }
}

const SPIED = [
  'appInfo', 'getSettings', 'setSettings', 'pickFolder', 'downloadTarget', 'writeClipboard', 'readClipboard', 'setTray', 'notify', 'startDaemon',
] as const;

/**
 * A FakeIpc from a route table ("GET /v1/pools/p1/history" → handler or
 * value; the query string is optional in the key). The non-api methods are
 * vi spies around FakeIpc's defaults, so tests can assert calls or override
 * answers (`fake.pickFolder.mockResolvedValue('/x')`). Used by stage-2 tests.
 */
export function makeFakeIpc(routes: Record<string, unknown> = {}) {
  const f = new FakeIpc();
  for (const [key, answer] of Object.entries(routes)) {
    const i = key.indexOf(' ');
    f.on(key.slice(0, i) as Method, key.slice(i + 1), answer);
  }
  for (const m of SPIED) vi.spyOn(f, m);
  return f as FakeIpc & { [K in (typeof SPIED)[number]]: MockInstance<FakeIpc[K]> };
}

/** Lets pending promises and Svelte effects run. */
export async function settle(): Promise<void> {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
}
