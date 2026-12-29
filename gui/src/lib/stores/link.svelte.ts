import type { Key } from '../i18n/index.svelte';
import { connection, MIN_API_LEVEL } from './connection.svelte';
import { update } from './update.svelte';

export type Link = 'up' | 'connecting' | 'updating' | 'down' | 'tooOld';

/** What banner and status box say about the connection. An update restarts the daemon; that is no failure. */
export function link(): Link {
  if (connection.state !== 'up') return update.running || update.settling ? 'updating' : connection.state;
  return connection.apiLevel !== null && connection.apiLevel < MIN_API_LEVEL ? 'tooOld' : 'up';
}

/**
 * What to say above values from blackup that may be old; null: they are current, or there are none.
 * The reason is named only when blackup is really not running. failed: the last load did not work.
 */
export function staleNote(known: boolean, failed: boolean): Key | null {
  const l = link();
  if (!known || (!failed && (l === 'up' || l === 'tooOld'))) return null;
  return l === 'down' ? 'settings.notRunning' : 'settings.old';
}
