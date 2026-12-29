<!-- The black column on the left: name, pages, pools. -->
<script lang="ts">
  import { onDestroy } from 'svelte';
  import { t } from '../../lib/i18n/index.svelte';
  import { needs } from '../../lib/needs.svelte';
  import { pausePhase } from '../../lib/pause';
  import { overallState, poolState } from '../../lib/poolText';
  import { href, route } from '../../lib/router.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { findPool, poolsStore } from '../../lib/stores/pools.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import StatusDot from '../../lib/ui/StatusDot.svelte';
  import Wordmark from '../../lib/ui/Wordmark.svelte';
  import PauseButton from './PauseButton.svelte';

  const store = poolsStore();
  onDestroy(store.dispose);

  const pools = $derived(store.value ?? []);
  const up = $derived(connection.state === 'up');
  const page = $derived(route.current.name);
  const shown = $derived.by(() => {
    const r = route.current;
    if (r.name !== 'pool' && r.name !== 'invite') return undefined;
    return findPool(pools, r.ref)?.id;
  });

  const here = (yes: boolean) => (yes ? 'page' : undefined);

  let list = $state<HTMLElement>();
  // the page may have been opened from elsewhere, with its pool scrolled out of the list
  $effect(() => {
    void route.current;
    if (shown) list?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest' });
  });
</script>

<div class="side">
  <div class="name"><Wordmark blinking={overallState() === 'syncing' && pausePhase() === ''} /></div>
  <nav aria-label={t('nav.label')}>
    <a href={href('/')} aria-current={here(page === 'overview')} data-testid="nav-overview">{t('nav.overview')}</a>
    <a href={href('/backup')} aria-current={here(page === 'hub')} data-testid="nav-backup">{t('nav.backup')}</a>
    <a href={href('/notifications')} aria-current={here(page === 'messages')} data-testid="nav-notifications">{t('nav.notifications')}{#if up && needs.unacked > 0}{' '}<span class="badge" data-testid="nav-notifications-badge">{needs.unacked}</span>{/if}</a>
    <a href={href('/settings')} aria-current={here(page === 'settings')} data-testid="nav-settings">{t('nav.settings')}</a>
    <p id="side-pools">{t('nav.pools')}</p>
    {#if up && store.error}<p class="failed" role="status">{t('nav.poolsFailed')}</p>{/if}
    {#if pools.length > 0}
      <ul bind:this={list} class={{ many: pools.length > 2 }} aria-labelledby="side-pools">
        {#each pools as p (p.id)}
          {@const s = poolState(p, !up || !!store.error)}
          <li>
            <a class={p.id === shown ? 'on-white' : 'on-black'} href={href(`/pool/${encodeURIComponent(p.id)}`)} aria-current={here(p.id === shown)}>
              <StatusDot state={s.dot} label={s.text} /> <bdi class="ellipsis" title={p.name}>{p.name}</bdi>
              {#if s.sign}<span class="sign {s.dot}" aria-hidden="true">{s.sign}</span>{/if}
            </a>
          </li>
        {/each}
      </ul>
    {/if}
    <a href={href('/add')} aria-current={here(page === 'add')} data-testid="nav-add"><Icon name="plus" size={16} />{t('nav.add')}</a>
  </nav>
  <PauseButton />
</div>

<style>
  /* scrolls as a whole only when even two pools do not fit */
  /* z-index: the pause menu is wider and must not go behind the page */
  .side { position: sticky; top: 0; z-index: 2; height: 100vh; overflow-y: auto; display: flex; flex-direction: column; padding: 22px 0 14px; background: var(--side); color: #fff; color-scheme: dark; }
  .name { flex: none; padding: 4px 24px 26px; }
  /* room for all links and two pools, or "Add pool" would lie under the pause button */
  nav { flex: 1; min-height: 366px; display: flex; flex-direction: column; gap: 2px; }
  nav > a { margin: 0 12px; }
  a { flex: none; display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 0 12px; border-radius: var(--r); text-decoration: none; }
  a:hover { background: rgb(255 255 255 / 0.12); }
  a[aria-current] { background: #fff; color: var(--side); font-weight: 700; }
  a:focus-visible { outline-color: #fff; }
  p { flex: none; margin: 0; padding: 18px 24px 4px; color: var(--smut); }
  p.failed { padding-top: 0; color: #fff; }
  .badge { margin-left: auto; padding: 0 8px; border-radius: 999px; background: var(--warn); color: var(--panel); font-size: 13px; font-weight: 400; }
  /* the 5 px keep the focus ring of the first and last pool from being cut */
  ul { list-style: none; flex: 0 1 auto; min-height: 0; overflow-y: auto; margin: -5px 0; padding: 5px 12px; scroll-padding: 5px; display: flex; flex-direction: column; gap: 2px; }
  ul.many { min-height: 100px; }
  li { flex: none; }
  @media (max-height: 640px) {
    .side { padding-top: 12px; }
    .name { padding-bottom: 12px; }
  }
  .sign { flex: none; margin-left: auto; color: var(--mut); }
  .sign.problem { color: var(--warn); font-weight: 700; }
</style>
