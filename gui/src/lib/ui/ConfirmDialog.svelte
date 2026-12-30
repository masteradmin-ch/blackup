<script lang="ts">
  import type { ComponentProps, Snippet } from 'svelte';
  import Dialog from './Dialog.svelte';
  import Button from './Button.svelte';
  import { t } from '../i18n/index.svelte';
  import { canAct } from '../stores/connection.svelte';

  let { open, title, confirmLabel, danger = false, busy = false, careful = false, wide = false, describedby, onconfirm, oncancel, children }: {
    open: boolean;
    title: ComponentProps<typeof Dialog>['title'];
    confirmLabel: string;
    danger?: boolean;
    busy?: boolean;
    /** For what a hasty click must not start. "Cancel" has the focus at first. While busy it is off, and all buttons keep the focus. */
    careful?: boolean;
    wide?: boolean;
    describedby?: string;
    onconfirm: () => void;
    oncancel: () => void;
    children: Snippet;
  } = $props();

  /** A click this soon after the question came up was meant for what was there before. */
  const HASTE_MS = 500;
  let since = 0;
  $effect(() => {
    if (open) since = performance.now();
  });
  /** Only of the pointer: detail is 0 for the keyboard and for tools for accessibility. Not by e.timeStamp: that comes from the clock of the display server. */
  const isHasty = (e: MouseEvent) => careful && e.detail > 0 && performance.now() < since + HASTE_MS;
</script>

<Dialog {open} {title} {describedby} {wide} first={careful ? '[data-testid="confirm-cancel"]' : undefined} onclose={oncancel} {children}>
  {#snippet actions()}
    <Button variant="secondary" keepsFocus={careful} disabled={careful && busy} onclick={oncancel} testid="confirm-cancel">{t('common.cancel')}</Button>
    <Button variant={danger ? 'danger' : 'primary'} {busy} keepsFocus={careful} disabled={!canAct()} onclick={(e) => { if (canAct() && !isHasty(e)) onconfirm(); }} testid="confirm-ok">{confirmLabel}</Button>
  {/snippet}
</Dialog>
