<!-- Both ways to a pool on one page. Both forms stay mounted, so that what was typed survives
     the switch; all of it, the invite code too, goes when the page is left. -->
<script lang="ts">
  import { href, type Way } from '../lib/router.svelte';
  import { t } from '../lib/i18n/index.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import CreatePool from './CreatePool.svelte';
  import JoinPool from './JoinPool.svelte';

  let { way }: { way?: Way } = $props();

  const uid = $props.id();
  const ways = $derived([
    { id: 'create', name: t('add.create'), hint: t('add.createHint') },
    { id: 'join', name: t('add.join'), hint: t('add.joinHint') },
  ] as const);
</script>

<section class="page">
  <header>
    <h1>{t('nav.add')}</h1>
    <p>{t('add.hint')}</p>
  </header>

  <div class="ways">
    {#each ways as w (w.id)}
      <a
        href={href(`/${w.id}`)}
        aria-current={way === w.id ? 'page' : undefined}
        aria-labelledby="{uid}-{w.id}"
        aria-describedby="{uid}-{w.id}-hint"
        data-testid="nav-{w.id}"
      >
        <strong id="{uid}-{w.id}">{w.name}</strong>
        <span id="{uid}-{w.id}-hint">{w.hint}</span>
      </a>
    {/each}
  </div>

  <div hidden={way !== 'create'}><Panel><CreatePool labelledby="{uid}-create" /></Panel></div>
  <div hidden={way !== 'join'}><Panel><JoinPool labelledby="{uid}-join" /></Panel></div>
</section>

<style>
  .page { display: flex; flex-direction: column; gap: 24px; }
  h1, p { margin: 0; }
  header p { margin-top: 4px; }
  header p, span { color: var(--mut); }
  .ways { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 12px; }
  a { display: flex; flex-direction: column; gap: 4px; padding: 14px 18px; background: var(--panel); border: 1px solid var(--line); border-radius: var(--r2); text-decoration: none; }
  a:hover { border-color: var(--ink); }
  /* the chosen way has a heavier frame, not only another colour */
  a[aria-current='page'] { border-color: var(--acc); box-shadow: inset 0 0 0 2px var(--acc); }
  /* a path in an error text has no place to break */
  .page :global(.error), .page :global(.error-text) { overflow-wrap: anywhere; }
  .page :global(.error-text) { margin: 12px 0 0; color: var(--warn); }
</style>
