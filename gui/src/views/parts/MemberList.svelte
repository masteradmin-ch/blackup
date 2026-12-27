<script lang="ts">
  import type { MemberView } from '../../lib/gen/model';
  import { formatBytes, formatDate, formatPercent, t } from '../../lib/i18n/index.svelte';

  let { members }: { members: MemberView[] } = $props();

  function syncText(m: MemberView): string {
    if (m.self) return t('common.none');
    if (m.completion === null || m.completion === undefined) return t('member.unknown');
    if (m.completion >= 100) return t('member.upToDate');
    return t('member.behind', { percent: formatPercent(m.completion), files: m.need_files, bytes: formatBytes(m.need_bytes) });
  }
</script>

<table class="members">
  <tbody>
    {#each members as m (m.device)}
      <tr data-testid="member-{m.device}">
        <td class="ellipsis" title={m.name}>{m.name}{#if m.self} ({t('member.self')}){/if}</td>
        <td>{#if !m.self}{m.online ? t('member.online') : t('member.offline')}{/if}</td>
        <td>{syncText(m)}</td>
        <td class="muted">
          {#if !m.self}
            {m.last_seen ? t('member.lastSeen', { when: formatDate(m.last_seen) }) : t('member.neverSeen')}
          {/if}
        </td>
      </tr>
    {/each}
  </tbody>
</table>

<style>
  .members { width: 100%; border-collapse: collapse; table-layout: fixed; }
  td { padding: 0.35rem 0.5rem 0.35rem 0; border-bottom: 1px solid var(--line); }
  .muted { color: var(--muted); }
</style>
