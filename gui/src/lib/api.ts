// Typed functions per daemon endpoint. Paths and bodies mirror
// internal/api/client.go exactly; the daemon validates everything.
import { ipc, type IpcError, type Method } from './ipc';
import { setNotes } from './stores/notes.svelte';
import type {
  ConflictDiffView, ConflictItem, ConflictsView, GitSettingsView, ResolveRequest, ResolveResult, CreatePoolRequest, CreateResult, JoinRequest, LeaveResult, NotifyStatusView, PoolDetail, PoolSettings,
  PauseView, PoolSettingsPatch, PoolSummary, StatusView, HistoryEntry, PendingView, PoolStatsView, PoolEvent, StatsView,
  RestoreRequest, BackupStatusView, HubBackupView, HubBackupSetRequest,
  RemoteView, AddressesView, AlarmView, NotifyAckRequest, NotifyAckResult, NotifySetRequest, NotifySetResult, ChannelTestResult,
  UpdateSettingsRequest, UpdateView, HubInfoView, StatesRequest, StatesView, BrowseRequest, BrowseView, PathHistoryRequest, PathHistoryView,
  RestorePreview, RestoreJob,
} from './gen/model';

export { notes } from './stores/notes.svelte';

/** model.DaemonStartingMessage: the daemon answers this until Syncthing is up. */
export const DAEMON_STARTING = 'blackup daemon is starting (waiting for Syncthing), try again shortly';

export class ApiError extends Error {
  kind: string;
  code?: string;
  constructor(kind: string, message: string, code?: string) {
    super(message);
    this.name = 'ApiError';
    this.kind = kind;
    this.code = code;
  }
}

function isIpcError(e: unknown): e is IpcError {
  return typeof e === 'object' && e !== null && 'kind' in e && 'message' in e;
}

export function toApiError(e: unknown): ApiError {
  if (e instanceof ApiError) return e;
  if (isIpcError(e)) {
    const kind = e.kind === 'internal' && e.message === DAEMON_STARTING ? 'starting' : e.kind;
    return new ApiError(kind, e.message, e.code ?? undefined);
  }
  return new ApiError('internal', e instanceof Error ? e.message : String(e));
}

/** onNotes: takes the notes of the answer; without it they go to the bar for notes. */
export async function call<T>(method: Method, path: string, body?: unknown, onNotes: (notes: string[]) => void = setNotes): Promise<T> {
  try {
    const r = await ipc.api(method, path, body);
    if (r.notes.length > 0) onNotes(r.notes);
    return r.body as T;
  } catch (e) {
    throw toApiError(e);
  }
}

export function poolPath(ref: string, suffix = ''): string {
  return `/v1/pools/${encodeURIComponent(ref)}${suffix}`;
}

export const status = () => call<StatusView>('GET', '/v1/status');
/** until: null lasts until resumed. */
export const pause = (until: Date | null) => call<PauseView>('POST', '/v1/pause', until ? { until: until.toISOString() } : {});
export const resume = () => call<PauseView>('POST', '/v1/resume');
export const listPools = () => call<PoolSummary[]>('GET', '/v1/pools');
export const showPool = (ref: string) => call<PoolDetail>('GET', poolPath(ref));
export const createPool = (req: CreatePoolRequest) => call<CreateResult>('POST', '/v1/pools', req);
export const joinPool = (req: JoinRequest) => call<PoolSummary>('POST', '/v1/join', req);
export const invite = async (ref: string) => (await call<{ code: string }>('GET', poolPath(ref, '/invite'))).code;
/**
 * The pool's conflicts. Daemons before API level 3 only send `files`; those
 * become path-only items (unknown sides, no file name), which the conflict
 * list shows without buttons. Before level 4 `file_count` and
 * `keep_versions_s` are missing.
 */
export type Conflicts = Partial<ConflictsView> & { items: ConflictItem[] };
export async function conflicts(ref: string): Promise<Conflicts> {
  const v = await call<Partial<ConflictsView>>('GET', poolPath(ref, '/conflicts'));
  const unknown = () => ({ exists: true, size: 0, mtime: '' });
  const items = v.items
    ?? (v.files ?? []).map((path) => ({ path, current_path: '', origin: '', regular: true, copy: unknown(), current: unknown() }));
  return { ...v, items };
}
export const gitSettings = () => call<GitSettingsView>('GET', '/v1/device/git-settings');
export const applyGitSettings = () => call<GitSettingsView>('POST', '/v1/device/git-settings');
export const updateInfo = () => call<UpdateView>('GET', '/v1/update');
export const updateCheck = () => call<UpdateView>('POST', '/v1/update/check');
export const updateSettings = (req: UpdateSettingsRequest) => call<UpdateView>('POST', '/v1/update/settings', req);
export async function conflictDiff(ref: string, path: string): Promise<ConflictDiffView> {
  const v = await call<ConflictDiffView>('GET', poolPath(ref, '/conflicts/diff') + '?' + new URLSearchParams({ path }).toString());
  return { ...v, lines: v.lines ?? [] };
}
export async function resolveConflicts(ref: string, req: ResolveRequest): Promise<ResolveResult> {
  const r = await call<ResolveResult>('POST', poolPath(ref, '/conflicts/resolve'), req);
  return { ...r, items: r.items ?? [] };
}
export const notifyStatus = () => call<NotifyStatusView>('GET', '/v1/notify/status');

export async function getIgnores(ref: string): Promise<string[]> {
  return (await call<{ patterns: string[] }>('GET', poolPath(ref, '/ignores'))).patterns ?? [];
}
export async function setIgnores(ref: string, patterns: string[]): Promise<string[]> {
  return (await call<{ patterns: string[] }>('PUT', poolPath(ref, '/ignores'), { patterns })).patterns ?? [];
}

export function setPoolSettings(ref: string, patch: PoolSettingsPatch): Promise<PoolSettings> {
  return call<PoolSettings>('POST', poolPath(ref, '/settings'), patch);
}

export async function openPool(ref: string): Promise<void> {
  await call('POST', poolPath(ref, '/open'));
}

export async function closePool(ref: string): Promise<void> {
  await call('POST', poolPath(ref, '/close'));
}

export function leavePool(ref: string): Promise<LeaveResult> {
  return call<LeaveResult>('POST', poolPath(ref, '/leave'));
}

export async function removeMember(ref: string, device: string): Promise<void> {
  await call('POST', poolPath(ref, '/remove'), { device });
}

export interface HistoryFilter {
  since?: string; // RFC 3339
  device?: string;
  path?: string;
  limit: number;
}

export function history(ref: string, q: HistoryFilter): Promise<HistoryEntry[]> {
  // same parameter order as the Go client: limit, since, device, path
  const p = new URLSearchParams({ limit: String(q.limit) });
  if (q.since) p.set('since', q.since);
  if (q.device) p.set('device', q.device);
  if (q.path) p.set('path', q.path);
  return call<HistoryEntry[]>('GET', poolPath(ref, '/history') + '?' + p.toString());
}

export function pending(ref: string, device: string, limit: number): Promise<PendingView> {
  const p = new URLSearchParams({ limit: String(limit) });
  if (device) p.set('device', device);
  return call<PendingView>('GET', poolPath(ref, '/pending') + '?' + p.toString());
}

export function poolStats(ref: string): Promise<PoolStatsView> {
  return call<PoolStatsView>('GET', poolPath(ref, '/stats'));
}

export function poolEvents(ref: string, limit: number): Promise<PoolEvent[]> {
  return call<PoolEvent[]>('GET', poolPath(ref, '/events') + '?limit=' + limit);
}

export function stats(): Promise<StatsView> {
  return call<StatsView>('GET', '/v1/stats');
}

// The explorer and restores that run in the daemon (API level 6).
export async function explorerStates(req: StatesRequest): Promise<StatesView> {
  const v = await call<StatesView>('POST', '/v1/explorer/states', req);
  return { ...v, states: v.states ?? [] };
}
export async function explorerBrowse(req: BrowseRequest): Promise<BrowseView> {
  const v = await call<BrowseView>('POST', '/v1/explorer/browse', req);
  return { ...v, entries: v.entries ?? [] };
}
export async function explorerHistory(req: PathHistoryRequest): Promise<PathHistoryView> {
  const v = await call<PathHistoryView>('POST', '/v1/explorer/history', req);
  return { ...v, entries: v.entries ?? [] };
}
export async function restorePreview(req: RestoreRequest): Promise<RestorePreview> {
  const v = await call<RestorePreview>('POST', '/v1/restore/preview', req);
  return { ...v, reasons: v.reasons ?? [] };
}
async function callJob(method: Method, path: string, body?: unknown): Promise<RestoreJob> {
  const j = await call<RestoreJob>(method, path, body);
  const request = { ...j.request, paths: j.request.paths ?? [] };
  return { ...j, request, summary: j.summary && { ...j.summary, skipped: j.summary.skipped ?? [] } };
}
export const restoreStart = (req: RestoreRequest) => callJob('POST', '/v1/restore/start', req);
/** The one that runs, or the last one since the daemon started; state '' without one. */
export const restoreJob = (pool: string) => callJob('GET', '/v1/restore/job?' + new URLSearchParams({ pool }).toString());
export const restoreCancel = (pool: string) => callJob('POST', '/v1/restore/cancel', { pool });

export async function backupStatus(ref: string): Promise<BackupStatusView[]> {
  return (await call<BackupStatusView[] | null>('GET', '/v1/backup/status?' + new URLSearchParams({ pool: ref }).toString())) ?? [];
}
export const hubBackupInfo = () => call<HubBackupView>('GET', '/v1/backup/hub-settings');
export const hubBackupSet = (req: HubBackupSetRequest) => call<HubBackupView>('POST', '/v1/backup/hub-settings', req);
export const remoteShow = () => call<RemoteView>('GET', '/v1/remote');

/**
 * A call that also asks the hub. If only that failed, the daemon answers with a note that
 * begins with prefix; the rest of it is hubError ('' if the hub answered). Other notes go to the bar.
 */
async function callHub<T>(method: Method, path: string, body: unknown, prefix: string): Promise<{ value: T; hubError: string }> {
  let hubError = '';
  const value = await call<T>(method, path, body, (notes) => {
    hubError = notes.find((n) => n.startsWith(prefix))?.slice(prefix.length) ?? '';
    const others = notes.filter((n) => !n.startsWith(prefix));
    if (others.length > 0) setNotes(others);
  });
  return { value, hubError };
}

/** hubError: why the hub's alarms are missing, '' if they are not. */
export async function notifyHistory(since?: string): Promise<{ alarms: AlarmView[]; hubError: string }> {
  const q = since ? '?' + new URLSearchParams({ since }).toString() : '';
  const { value, hubError } = await callHub<AlarmView[] | null>('GET', '/v1/notify/history' + q, undefined, 'alarms of the hub not listed: ');
  return { alarms: value ?? [], hubError };
}
/** hubError: why the hub's alarms were not acknowledged by "all", '' if they were. */
export async function notifyAck(req: NotifyAckRequest): Promise<{ hubError: string }> {
  const { hubError } = await callHub<NotifyAckResult>('POST', '/v1/notify/ack', req, 'alarms of the hub not marked as read: ');
  return { hubError };
}
export const notifySet = (req: NotifySetRequest) => call<NotifySetResult>('POST', '/v1/notify/settings', req);
export async function notifyTest(channel: string): Promise<ChannelTestResult[]> {
  return (await call<ChannelTestResult[] | null>('POST', '/v1/notify/test', { channel })) ?? [];
}

export async function setDeviceName(name: string): Promise<void> {
  await call('PUT', '/v1/device/name', { name });
}
export const deviceAddresses = () => call<AddressesView>('GET', '/v1/device/addresses');
export const setDeviceAddresses = (addresses: string[]) => call<AddressesView>('PUT', '/v1/device/addresses', { addresses });
export const remoteInfo = () => call<HubInfoView>('GET', '/v1/remote/info');
export const remoteSet = (target: string) => call<RemoteView>('PUT', '/v1/remote', { target });
export async function remoteClear(): Promise<void> {
  await call('DELETE', '/v1/remote');
}
