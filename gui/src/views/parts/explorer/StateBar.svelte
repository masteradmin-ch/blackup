<!-- The toolbar: from state to state, the calendar, the search. -->
<script lang="ts">
  import { tick, untrack } from 'svelte';
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { stateText } from '../../../lib/explorerText';
  import { t } from '../../../lib/i18n/index.svelte';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Calendar from './Calendar.svelte';
  import { LIST_NOTICE_ID } from './ListNotice.svelte';

  let { explorer }: { explorer: Explorer } = $props();

  const uid = $props.id();
  const has = $derived(explorer.states.length > 0);
  let wanted = $state(false);
  const open = $derived(wanted && has);
  let trigger: HTMLButtonElement;
  let popup = $state<HTMLElement>();

  function close() {
    wanted = false;
    trigger.focus({ preventScroll: true });
  }
  // the last state can go while the calendar is open
  $effect(() => {
    if (has || !untrack(() => wanted)) return;
    wanted = false;
    if (document.activeElement === document.body) trigger.focus({ preventScroll: true });
  });
  async function day(id: string) {
    explorer.goState(id);
    await tick();
    popup?.scrollIntoView({ block: 'nearest' }); // the times have come below the days
  }
  function choose(id: string) {
    close();
    explorer.goState(id);
  }
  function key(e: KeyboardEvent) {
    if (e.key !== 'Escape') return;
    e.preventDefault();
    e.stopPropagation();
    close();
  }
  const outside = (at: EventTarget | null) => at instanceof Node && !popup?.contains(at) && !trigger.contains(at);
  const leave = (at: EventTarget | null) => { if (open && outside(at)) wanted = false; };

  function searchKey(e: KeyboardEvent) {
    if (e.key !== 'Escape' || !explorer.search) return;
    e.preventDefault();
    explorer.setSearch('');
  }
</script>

<svelte:window onpointerdown={(e) => leave(e.target)} />

<div class="bar">
  <!-- off but still in the tab order: who steps with the keyboard keeps the place -->
  <button type="button" class="btn square" aria-label={t('explorer.older')} aria-disabled={!explorer.canOlder} onclick={() => explorer.older()} data-testid="explorer-older"><Icon name="left" size={20} /></button>
  <button bind:this={trigger} type="button" class="btn" aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? `${uid}-calendar` : undefined}
          aria-disabled={!has} aria-describedby={has ? undefined : LIST_NOTICE_ID} onclick={() => { if (has) wanted = !wanted; }} data-testid="explorer-state">
    <Icon name="calendar" size={20} /><span>{explorer.at && explorer.current ? t('explorer.state', { when: stateText(explorer.current, explorer.states) }) : t('explorer.stateNow')}</span>
  </button>
  <button type="button" class="btn square" aria-label={t('explorer.newer')} aria-disabled={!explorer.canNewer} onclick={() => explorer.newer()} data-testid="explorer-newer"><Icon name="right" size={20} /></button>
  <input type="search" aria-label={t('explorer.search')} placeholder={t('explorer.search')} value={explorer.search}
         oninput={(e) => explorer.setSearch(e.currentTarget.value)} onkeydown={searchKey} data-testid="explorer-search" />
  {#if open}
    <div class="popup" id="{uid}-calendar" bind:this={popup} role="dialog" aria-label={t('explorer.calendar')} tabindex="-1" onkeydown={key}
         onfocusout={(e) => leave(e.relatedTarget)} {@attach (el) => el.scrollIntoView({ block: 'nearest' })} data-testid="explorer-calendar">
      <Calendar states={explorer.states} at={explorer.at} onday={day} onchoose={choose} />
    </div>
  {/if}
</div>

<style>
  .bar { position: relative; display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .square { width: 44px; padding: 0; }
  input { flex: 1 1 180px; min-width: 0; min-height: 44px; padding: 0 12px; border: 1px solid var(--mut); border-radius: var(--r); background: var(--panel); color: var(--ink); }
  input::placeholder { color: var(--mut); opacity: 1; }
  input::-webkit-search-cancel-button { filter: grayscale(1); cursor: pointer; }
  input:placeholder-shown::-webkit-search-cancel-button { display: none; } /* it would cut the text */
  .popup { position: absolute; z-index: 6; top: 52px; left: 0; width: 356px; max-width: 100%; padding: 14px; background: var(--panel); border: 1px solid var(--line); border-radius: var(--r2); box-shadow: 0 12px 32px rgb(0 0 0 / 0.22); }
  .popup:focus { outline: none; }
  @media (max-width: 960px) { .btn:not(.square) { padding: 0 12px; } }
</style>
