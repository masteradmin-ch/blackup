<script lang="ts">
  import type { Snippet } from 'svelte';
  import Dialog from './Dialog.svelte';
  import Button from './Button.svelte';
  import { t } from '../i18n/index.svelte';
  import { canAct } from '../stores/connection.svelte';

  let { open, title, confirmLabel, danger = false, busy = false, onconfirm, oncancel, children }: {
    open: boolean;
    title: string;
    confirmLabel: string;
    danger?: boolean;
    busy?: boolean;
    onconfirm: () => void;
    oncancel: () => void;
    children: Snippet;
  } = $props();
</script>

<Dialog {open} {title} onclose={oncancel} {children}>
  {#snippet actions()}
    <Button variant="secondary" onclick={oncancel} testid="confirm-cancel">{t('common.cancel')}</Button>
    <Button variant={danger ? 'danger' : 'primary'} {busy} disabled={!canAct()} onclick={() => { if (canAct()) onconfirm(); }} testid="confirm-ok">{confirmLabel}</Button>
  {/snippet}
</Dialog>
