<!-- Everything that is set for this device or this window, on one page. /device, /updates and /traffic lead to their section. -->
<script lang="ts">
  import { tick } from 'svelte';
  import { t } from '../lib/i18n/index.svelte';
  import type { Section } from '../lib/router.svelte';
  import Device from './Device.svelte';
  import GuiSettings from './GuiSettings.svelte';
  import Traffic from './Traffic.svelte';
  import Updates from './Updates.svelte';

  let { section }: { section?: Section } = $props();

  /** How long a section is held in place while the page above it still loads. */
  const HOLD_MS = 3000;
  const TAKES_OVER = ['wheel', 'touchstart', 'pointerdown', 'keydown'];

  let page: HTMLElement;

  $effect(() => {
    if (section) return reveal(section);
  });

  /** Scrolls to the section and puts the focus on its heading. Returns how to stop holding it. */
  function reveal(to: Section): () => void {
    let live = true;
    let stop = () => {};
    // after the shell has moved the focus to the new page
    void tick().then(() => {
      const heading = page.querySelector<HTMLElement>(`[data-section="${to}"] h2`);
      if (!live || !heading) return;
      heading.tabIndex = -1;
      heading.focus({ preventScroll: true });
      const calm = typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches;
      heading.scrollIntoView({ block: 'start', behavior: calm ? 'auto' : 'smooth' });
      // what loads above moves it: keep it there until the user takes over
      let first = true;
      const grows = new ResizeObserver(() => {
        if (first) first = false; // the size it has already
        else heading.scrollIntoView({ block: 'start' });
      });
      grows.observe(page);
      const timer = setTimeout(() => stop(), HOLD_MS);
      stop = () => {
        grows.disconnect();
        clearTimeout(timer);
        for (const e of TAKES_OVER) removeEventListener(e, stop);
      };
      for (const e of TAKES_OVER) addEventListener(e, stop, { passive: true });
    });
    return () => {
      live = false;
      stop();
    };
  }
</script>

<div class="page" bind:this={page}>
  <h1>{t('nav.settings')}</h1>
  <div data-section="device"><Device /></div>
  <GuiSettings>
    {#snippet middle()}
      <div data-section="updates"><Updates /></div>
      <div data-section="traffic"><Traffic /></div>
    {/snippet}
  </GuiSettings>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: 28px; }
  h1 { margin: 0; }
  /* a heading that was jumped to: the ring around its words, not across the page */
  .page :global(h2) { width: fit-content; scroll-margin-top: 16px; }
  .page :global(h2:focus-visible) { outline-offset: 0; } /* clear of the sentence below */
  /* what the sections share */
  .page :global(.part) { display: flex; flex-direction: column; align-items: flex-start; gap: 8px; min-width: 0; overflow-wrap: anywhere; }
  .page :global(.part > .row) { align-self: stretch; }
  .page :global(.part > .field) { align-self: stretch; margin: 0; }
  .page :global(.part .field-row) { flex-wrap: wrap; }
  .page :global(.part .field-row input) { flex: 1 1 220px; }
  .page :global(.part p) { margin: 0; }
  .page :global(.row) { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .page :global(.muted) { color: var(--mut); }
  .page :global(.check) { display: flex; align-items: center; gap: 10px; min-height: 44px; }
  /* a notice that is a row of a panel needs no frame of its own */
  .page :global(.panel > .banner) { border-width: 3px 0 0; }
  .page :global(.error-text) { margin: 0; color: var(--warn); overflow-wrap: anywhere; }
</style>
