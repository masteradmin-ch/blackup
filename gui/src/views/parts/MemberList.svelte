<!-- The devices of one pool: what each has of it, and when the absent ones were here last. -->
<script lang="ts">
  import { DOT, memberCell, ownCell, type Cell } from '../../lib/board';
  import { deviceIcons } from '../../lib/deviceIcons.svelte';
  import type { MemberView, PoolSummary } from '../../lib/gen/model';
  import { formatBytes, formatDate, formatPercent, t } from '../../lib/i18n/index.svelte';
  import { poolStateText } from '../../lib/poolText';
  import Icon from '../../lib/ui/Icon.svelte';

  /** stale: what is known of the pool is not current. alone: this device hears nobody, because of a pause. */
  let { pool, members, stale, paused, alone }: { pool: PoolSummary; members: MemberView[]; stale: boolean; paused: boolean; alone: boolean } = $props();
  const opts = $derived({ stale, paused, alone });
  const cut = $derived(stale || paused || alone);

  const icons = deviceIcons();

  /** What another device is known to lack; rounded down, so never "100%". */
  function missing(m: MemberView): string {
    if (typeof m.completion !== 'number' || m.need_files === 0) return '';
    const percent = formatPercent(Math.min(99.9, Math.floor(m.completion * 10) / 10));
    return t('member.behind', { percent, count: m.need_files, bytes: formatBytes(m.need_bytes) });
  }

  function syncText(m: MemberView, c: Cell): string {
    switch (c.state) {
      case 'ok': return t('board.ok');
      case 'paused': return t('board.paused');
      case 'offline': return t('member.offline');
      case 'unknown': return t('board.unknown');
      case 'syncing': return m.self ? poolStateText(pool) : missing(m) || t('pool.state.syncing', { percent: formatPercent(c.percent ?? 0) });
      default: return poolStateText(pool); // this device, joining or leaving
    }
  }

  function lastSeen(m: MemberView): string | undefined {
    if (m.last_seen) return t('member.lastSeen', { when: formatDate(m.last_seen) });
    return !cut && m.never_seen ? t('member.neverSeen') : undefined; // without a time it may also be that nobody knows
  }
  function seenText(m: MemberView): string {
    if (m.self || cut) return '';
    return m.online ? t('member.online') : lastSeen(m) ?? '';
  }
</script>

<ul class="list" role="list" data-testid="members">
  {#each members as m (m.device)}
    {@const c = m.self ? ownCell(pool, opts) : memberCell(m, opts)}
    <li data-testid="member-{m.device}">
      <span class="icon">{#if icons.ready}<Icon name={icons.of(m)} />{/if}</span>
      <div class="who">
        <strong title={m.device}><bdi>{m.name || m.device}</bdi>{#if m.self}{' '}({t('member.self')}){/if}</strong>
        {' '}<span class="muted" title={m.self ? undefined : lastSeen(m)}>{seenText(m)}</span>
      </div>
      <div class="sync">
        <span class="state"><span class="dot {DOT[c.state]}" aria-hidden="true"></span>{syncText(m, c)}</span>
        {#if c.state === 'offline' && missing(m)}{' '}<span class="muted">{missing(m)}</span>{/if}
      </div>
    </li>
  {/each}
</ul>

<style>
  li { display: flex; align-items: center; gap: 8px 16px; }
  .icon { flex: none; width: 24px; height: 24px; }
  .who { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .who .muted { display: block; }
  .sync { display: flex; flex-direction: column; align-items: flex-end; max-width: 60%; text-align: right; }
  .state .dot { margin-right: 8px; } /* in the text, so it stays at its first word when that wraps */
  .muted { color: var(--mut); }
</style>
