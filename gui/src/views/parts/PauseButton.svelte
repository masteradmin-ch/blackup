<!-- At the bottom of the sidebar: pause this device, or go on. -->
<script lang="ts">
  import { toApiError } from '../../lib/api';
  import { t } from '../../lib/i18n/index.svelte';
  import { canPause, pausePhase, requestPause, requestResume, type PauseChoice } from '../../lib/pause';
  import Icon from '../../lib/ui/Icon.svelte';
  import Menu from '../../lib/ui/Menu.svelte';

  const paused = $derived(pausePhase() === 'paused');
  const items = $derived((['hour', 'morning', 'open'] as const).map((id) => ({ id, label: t(`pause.${id}`) })));

  /** What was asked for last and is not answered yet; the other one can be asked for meanwhile. */
  let busy = $state<'pause' | 'resume' | null>(null);
  let latest = 0;
  let failed = $state('');
  let box = $state<HTMLElement>();

  // One button takes the other's place, maybe because of the command line. The
  // focus, on the button or in its menu, goes along instead of getting lost.
  let held = false;
  $effect.pre(() => {
    void paused;
    held = !!box?.contains(document.activeElement);
  });
  $effect(() => {
    void paused;
    failed = '';
    busy = null; // it has happened, whatever the answer still has to say
    if (held && !box?.contains(document.activeElement)) box?.querySelector('button')?.focus();
  });

  async function run(action: 'pause' | 'resume', request: () => Promise<unknown>) {
    if (busy === action) return;
    const mine = ++latest;
    busy = action;
    failed = '';
    try {
      await request();
    } catch (e) {
      if (mine === latest) failed = t(action === 'pause' ? 'pause.failed' : 'pause.resumeFailed', { error: toApiError(e).message });
    } finally {
      if (mine === latest) busy = null;
    }
  }
  const pause = (id: string) => run('pause', () => requestPause(id as PauseChoice));
  const resume = () => run('resume', requestResume);
</script>

{#if canPause()}
  <div class="pause" bind:this={box}>
    {#if failed}<p role="alert">{failed}</p>{/if}
    {#if paused}
      <!-- not "disabled" while it waits: that would take the focus away -->
      <button type="button" class="pause-button" aria-disabled={busy === 'resume'} aria-busy={busy === 'resume'} data-testid="resume" onclick={resume}>
        <Icon name="play" size={18} />{t('pause.resume')}
      </button>
    {:else}
      <Menu class="pause-button" label={t('pause.button')} note={t('pause.note')} {items} disabled={busy === 'pause'} onpick={pause} testid="pause">
        <Icon name="pause" size={18} />{t('pause.button')}
      </Menu>
    {/if}
  </div>
{/if}

<style>
  .pause { flex: none; padding: 12px 12px 0; }
  .pause :global(.pause-button) { display: flex; align-items: center; justify-content: center; gap: 8px; width: 100%; min-height: 44px; border: 1px solid var(--smut); border-radius: var(--r); background: none; color: #fff; cursor: pointer; }
  .pause :global(.pause-button:hover) { background: rgb(255 255 255 / 0.12); }
  .pause :global(.pause-button:focus-visible) { outline-color: #fff; }
  .pause :global(.pause-button[aria-disabled='true']) { opacity: 0.55; cursor: default; }
  p { margin: 0 0 10px; padding: 0 12px; font-size: 13px; overflow-wrap: anywhere; }
</style>
