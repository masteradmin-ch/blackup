import type { PoolSummary } from './gen/model';
import { t } from './i18n/index.svelte';

/** Another device says that this one was removed; blackup waits until that is certain. */
export function maybeRemoved(p: PoolSummary): boolean {
  return p.status === 'removed' && p.state === 'removed (provisional)';
}

/** What blackup reports of a refused pool besides the refusal itself, e.g. an unreadable invite; '' as a rule. */
export function refusedFor(p: PoolSummary): string {
  return (p.error ?? '').replace(/(; )?join not accepted yet\b.*$/s, '');
}

/**
 * Why a pool does not work here, '' if there is nothing to say. What blackup
 * itself writes about a refused or removed device is meant for the command
 * line; about the folder it is the only one who knows.
 */
export function poolReason(p: PoolSummary): string {
  if (p.status === 'rejected') {
    const other = refusedFor(p);
    return other ? t('pool.reason.rejectedFor', { reason: other }) : t('pool.reason.rejected');
  }
  if (maybeRemoved(p)) return t('pool.reason.removed');
  if (!p.error) return '';
  return p.status === 'member' ? t('detail.error', { error: p.error }) : t('banner.down.reason', { reason: p.error });
}
