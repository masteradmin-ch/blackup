<script lang="ts">
  import type { Snippet } from 'svelte';

  let { kind = 'info', title, testid, children }: {
    kind?: 'info' | 'warning' | 'error';
    title?: string;
    testid?: string;
    children?: Snippet;
  } = $props();
</script>

<!-- text in it goes into a p: WebKitGTK hides a span in here from screen readers -->
<div class="banner {kind}" role={kind === 'info' ? 'status' : 'alert'} data-testid={testid}>
  {#if title}<strong>{title}</strong>{/if}
  {@render children?.()}
</div>
