<script lang="ts">
  import type { Snippet } from 'svelte';

  let { open, title, onclose, children, actions }: {
    open: boolean;
    title: string;
    onclose: () => void;
    children: Snippet;
    actions?: Snippet;
  } = $props();

  const uid = $props.id();
  let el = $state<HTMLDivElement | null>(null);
  // focus the dialog on open so Escape works without a click
  $effect(() => {
    if (open) el?.focus();
  });

  function key(e: KeyboardEvent) {
    if (e.key === 'Escape') onclose();
  }
</script>

{#if open}
  <div class="backdrop">
    <div class="dialog" bind:this={el} role="dialog" aria-modal="true" aria-labelledby="{uid}-title" tabindex="-1" onkeydown={key}>
      <h2 id="{uid}-title">{title}</h2>
      {@render children()}
      {#if actions}<div class="actions">{@render actions()}</div>{/if}
    </div>
  </div>
{/if}
