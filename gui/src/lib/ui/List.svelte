<script lang="ts" generics="T">
  import type { Snippet } from 'svelte';

  let { items, empty, row, testid }: { items: T[]; empty: string; row: Snippet<[T]>; testid?: string } = $props();
</script>

{#if items.length === 0}
  <p class="empty" data-testid={testid ? `${testid}-empty` : undefined}>{empty}</p>
{:else}
  <ul class="list" data-testid={testid}>
    {#each items as item}
      <li>{@render row(item)}</li>
    {/each}
  </ul>
{/if}
