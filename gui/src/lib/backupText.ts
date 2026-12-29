import type { AlarmView, BackupStatusView } from './gen/model';
import type { TrayState } from './ipc';
import { formatBytes, formatDate, t } from './i18n/index.svelte';

function stateText(b: BackupStatusView): string {
  switch (b.state) {
    case 'OK': return t('backup.state.ok');
    case 'PENDING': return t('backup.state.pending');
    case 'RUNNING': return t('backup.state.running');
    case 'FAILING': return b.failing_since ? t('backup.state.failingSince', { when: formatDate(b.failing_since) }) : t('backup.state.failing');
    case 'CONFIG ERROR': return t('backup.state.config');
    case 'SUSPICIOUS': return t('backup.state.suspicious');
    case 'DISABLED': return t('backup.disabled');
    default: return b.state || t('pool.state.unknown'); // from a newer blackup
  }
}

const TROUBLE = ['FAILING', 'CONFIG ERROR', 'SUSPICIOUS'];

/**
 * What the page says about one pool's backup. A problem is only what has an open alarm, because that
 * is what overview, sidebar and tray count: one failed try is repeated by itself, and what the user
 * has acknowledged no longer needs them. stale: only the last known state.
 */
export function backupState(enabled: boolean, b: BackupStatusView | undefined, alarm: AlarmView | undefined, stale: boolean): { dot: TrayState; text: string } {
  const off = !enabled || b?.state === 'DISABLED';
  let text = off ? t('backup.disabled') : b ? stateText(b) : t('pool.state.unknown');
  if (alarm && !(b && !off && TROUBLE.includes(b.state))) text = t('overall.problem'); // never "Backed up" next to an alarm
  const dot = alarm ? 'problem' : stale ? 'down' : off ? 'paused' : b?.state === 'OK' ? 'ok' : b?.state === 'RUNNING' ? 'syncing' : 'down';
  return { dot, text: stale ? t('backup.lastKnown', { state: text }) : text };
}

/** When and how much, in parts that stay whole when the line breaks. */
export function backupFacts(b: BackupStatusView): string[] {
  if (!b.last_success) return [t('backup.never')];
  return [
    t('backup.lastSuccess', { when: formatDate(b.last_success) }),
    t('backup.archives', { count: b.archives }),
    t('versions.files', { count: b.last_files }),
    t('backup.stored', { bytes: formatBytes(b.dedup_bytes) }),
  ];
}
