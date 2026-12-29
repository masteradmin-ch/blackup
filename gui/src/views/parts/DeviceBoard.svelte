<!-- Which device has what: a row per pool, a column per device. -->
<script lang="ts">
  import { ApiError, toApiError } from '../../lib/api';
  import { board, DOT, type BoardDevice, type Cell } from '../../lib/board';
  import { deviceIcons } from '../../lib/deviceIcons.svelte';
  import type { PoolSummary } from '../../lib/gen/model';
  import { formatDate, formatDay, formatPercent, t } from '../../lib/i18n/index.svelte';
  import type { DeviceIcon } from '../../lib/ipc';
  import { poolReason } from '../../lib/poolReason';
  import { poolState, poolStateText } from '../../lib/poolText';
  import { href } from '../../lib/router.svelte';
  import { pickIcon } from '../../lib/settings';
  import Icon from '../../lib/ui/Icon.svelte';
  import Menu from '../../lib/ui/Menu.svelte';
  import ErrorText from './ErrorText.svelte';

  /** stale: the pools are only the last known ones. alone: this device hears nobody. */
  let { pools, stale, paused, alone = false }: { pools: PoolSummary[]; stale: boolean; paused: boolean; alone?: boolean } = $props();

  const view = $derived(board(pools, { stale, paused, alone }));

  const deviceIcon = deviceIcons();
  let error = $state<ApiError | null>(null);

  const icons = (now: DeviceIcon) => (['laptop', 'desktop', 'server'] as const).map((id) => ({ id, label: t(`board.icon.${id}`), checked: id === now }));

  async function pick(device: string, icon: string) {
    error = null;
    try {
      deviceIcon.set((await pickIcon(device, icon as DeviceIcon, view.devices.map((d) => d.device))).device_icons);
    } catch (e) {
      error = toApiError(e);
    }
  }

  const nameOf = (d: BoardDevice) => d.name || t('board.self');
  function fullName(d: BoardDevice): string {
    const more = [d.self && d.name ? t('member.self') : '', d.shortId].filter(Boolean).join(', ');
    return more ? `${nameOf(d)} (${more})` : nameOf(d);
  }

  function cellText(c: Cell): string {
    if (c.state === 'syncing') return formatPercent(c.percent ?? 0);
    return t(`board.${c.state}`);
  }
  const nowrap = (s: string) => s.replace(/\s/g, '\u00a0');
  const sinceText = (c: Cell, when: string) => t(c.state === 'offline' ? 'member.lastSeen' : 'board.lastSynced', { when });

  /** What keeps a pool from being in sync here at all, whatever else needs the user; the colour is the sidebar's. */
  const trouble = (p: PoolSummary) => (!stale && (p.error || p.status !== 'member') ? { text: poolStateText(p), dot: poolState(p, false).dot } : null);
  const noneText = (p: PoolSummary, d: BoardDevice) => (d.self ? poolStateText(p) : t('board.none'));

  // columns out of sight on either side: scroll bars hide themselves on many desktops
  let left = $state(0);
  let width = $state(0);
  let full = $state(0);
</script>

<div class="panel board" class:more={left + width < full - 1} data-testid="device-board">
  <div class="scroll" class:scrolled={left > 0} bind:clientWidth={width} onscroll={(e) => (left = e.currentTarget.scrollLeft)}>
    <table bind:offsetWidth={full} aria-label={t('board.label')} style:min-width="{160 + 112 * view.devices.length}px">
      <colgroup>
        <col style:width="{160 / (1.6 + view.devices.length)}%" />
        {#each view.devices as d (d.device)}<col />{/each}
      </colgroup>
      <thead>
        <tr>
          <th scope="col" class="pool">{t('nav.pools')}</th>
          {#each view.devices as d (d.device)}
            {@const icon = deviceIcon.of(d)}
            <th scope="col" aria-label={fullName(d)}>
              <div class="icon">
                {#if deviceIcon.ready && d.device}
                  <Menu class="pick" label={t('board.icon', { device: fullName(d) })} items={icons(icon)} onpick={(id) => void pick(d.device, id)} testid="device-icon-{d.device}">
                    <Icon name={icon} size={38} />
                  </Menu>
                {:else if deviceIcon.ready}
                  <Icon name={icon} size={38} />
                {/if}
              </div>
              <bdi class="ellipsis name" title={fullName(d)}>{nameOf(d)}</bdi>
            </th>
          {/each}
        </tr>
      </thead>
      <tbody data-testid="pool-list">
        {#each view.rows as { pool: p, cells } (p.id)}
          {@const s = trouble(p)}
          <tr data-testid="pool-row-{p.name}">
            <th scope="row" class="pool">
              <a class="ellipsis" href={href(`/pool/${encodeURIComponent(p.id)}`)} title={p.name}><bdi>{p.name}</bdi></a>
              {#if s}{' '}<span class="trouble {s.dot}" title={poolReason(p) || undefined}>{s.text}</span>{/if}
              {' '}<bdi class="ellipsis path" title={p.path}>{p.path}</bdi>
            </th>
            {#each cells as c, i (view.devices[i]!.device)}
              {#if c.state === 'none'}
                {@const text = noneText(p, view.devices[i]!)}
                <td aria-label={text} title={text}>–</td>
              {:else}
                <td>
                  <span class="state"><span class="dot {DOT[c.state]}" aria-hidden="true"></span>{cellText(c)}{#if c.missing},{/if}</span>
                  {#if c.missing}{' '}<span class="missing">{t('board.missing', { count: c.missing })}</span>{/if}
                  {#if c.since}{' '}<span class="since" title={sinceText(c, formatDate(c.since))}>{sinceText(c, nowrap(formatDay(c.since)))}</span>{/if}
                </td>
              {/if}
            {/each}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
  {#if error}<ErrorText {error} />{/if}
</div>

<style>
  .board { position: relative; }
  .more::after { content: ''; position: absolute; inset: 0 0 0 auto; width: 12px; padding: 0; border: 0; background: linear-gradient(to right, transparent, var(--line)); pointer-events: none; }
  /* the pool names stay, so a column reached with Tab must not end up below them */
  .scroll { overflow-x: auto; padding: 0; scroll-padding-left: 200px; }
  /* not collapsed: the lines of a sticky column would stay behind */
  table { width: 100%; table-layout: fixed; border-spacing: 0; text-align: center; }
  th, td { padding: 12px 6px; font-weight: 400; }
  tbody th, tbody td { border-top: 1px solid var(--line); }
  .pool { position: sticky; left: 0; z-index: 1; padding-left: 20px; background: var(--panel); text-align: left; }
  thead th { padding-top: 18px; padding-bottom: 14px; background: var(--head); vertical-align: bottom; }
  .scrolled .pool { box-shadow: 1px 0 var(--line); }
  thead .pool { background: var(--head); font-size: 18px; font-weight: 700; }
  .icon { display: grid; place-items: center; min-height: 44px; }
  .icon :global(.pick) { display: grid; place-items: center; width: 56px; height: 44px; padding: 0; border: 0; border-radius: var(--r); background: none; color: inherit; cursor: pointer; }
  .icon :global(.pick:hover) { background: var(--bg); }
  .icon :global(.pick:focus-visible) { outline-offset: -3px; }
  .name, .path, .pool a { display: block; }
  .name { font-weight: 600; }
  .pool a { width: fit-content; max-width: 100%; font-size: 17px; font-weight: 700; line-height: 30px; text-decoration: none; }
  .pool a:hover { text-decoration: underline; text-underline-offset: 4px; }
  .pool a:focus-visible { outline-offset: -2px; }
  .path { color: var(--mut); }
  .trouble { display: block; font-weight: 600; }
  .trouble.problem { color: var(--warn); }
  .state { display: inline-flex; align-items: center; gap: 8px; }
  .missing, .since { display: block; margin-top: 2px; font-size: 13px; line-height: 1.35; }
  .since { color: var(--mut); }
</style>
