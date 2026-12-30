<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { toApiError, type ApiError } from '../../lib/api';
  import { t, hasKey } from '../../lib/i18n/index.svelte';
  import { notStartedText, pausePhase, requestResume } from '../../lib/pause';
  import { shownText } from '../../lib/shownName';
  import { summary } from '../../lib/stores/connection.svelte';
  import Button from '../../lib/ui/Button.svelte';

  // null renders nothing, so views can write <ErrorText error={err} /> unconditionally
  // reveal: scroll there when it appears, for an error that may land below the fold
  let { error, reveal = false }: { error: ApiError | null; reveal?: boolean } = $props();
  const show = (el: Element) => el.scrollIntoView({ block: 'nearest' });

  // Refused because of the pause. That counts from the start, even if the watch
  // has not told of the pause yet; over: this pause has ended since.
  let over = $state(false);
  let resumeFailed = $state('');
  let busy = $state(false);
  let box = $state<HTMLElement>();
  let seen = false;
  $effect.pre(() => {
    void error;
    over = false;
    seen = untrack(pausePhase) === 'paused';
  });
  // a page that asks again by itself brings the same error every time
  const code = $derived(error?.code);
  $effect.pre(() => {
    void code;
    resumeFailed = '';
  });
  $effect.pre(() => {
    if (pausePhase() === 'paused') {
      seen = true;
      over = false;
    } else if (seen) over = true;
  });

  async function resume() {
    const held = !!box?.contains(document.activeElement);
    const mine = error;
    busy = true;
    resumeFailed = '';
    try {
      await requestResume();
      if (mine === error) over = true;
    } catch (e) {
      resumeFailed = t('pause.resumeFailed', { error: shownText(toApiError(e).message) });
    } finally {
      busy = false;
    }
    await tick();
    // the button is gone; not if the user has moved on meanwhile
    if (over && held && (document.activeElement === document.body || box?.contains(document.activeElement))) box?.focus();
  }

  const said = $derived.by((): { title: string; text?: string; raw?: string; resume?: boolean } | null => {
    if (!error) return null;
    if (error.code === 'paused' && !over) return { title: `${t('pause.refused')}.`, text: t('pause.refusedText'), resume: true };
    if (error.code === 'paused' || error.code === 'syncthing_not_ready') {
      if (pausePhase() === 'failed') return { title: `${t('pause.notStarted')}.`, text: notStartedText(summary.value?.pause_error) };
      if (error.code === 'paused' && pausePhase() !== 'starting') return { title: `${t('pause.over')}.`, text: t('pause.tryAgain') };
      return { title: `${t('pause.startingAgain')}.`, text: t('pause.tryLater') };
    }
    const key = `error.kind.${error.kind}`;
    return { title: hasKey(key) ? t(key) : t('error.kind.internal'), raw: shownText(error.message) };
  });
</script>

{#if said}
  <p class="error-text" role="alert" tabindex="-1" bind:this={box} {@attach reveal && show}>
    <strong>{said.title}</strong> {#if said.raw !== undefined}<bdi>{said.raw}</bdi>{:else}{said.text}{/if}
    {#if resumeFailed}{resumeFailed}{/if}
    {#if said.resume}<span class="resume"><Button variant="secondary" {busy} onclick={resume}>{t('pause.resume')}</Button></span>{/if}
  </p>
{/if}

<style>
  .resume { display: block; margin-top: 8px; }
</style>
