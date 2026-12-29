<script lang="ts">
  import type { Snippet } from 'svelte';

  /** A box with one row per child, below its title and one sentence about it. */
  let { title, hint, testid, children }: {
    title?: string;
    hint?: string;
    testid?: string;
    children: Snippet;
  } = $props();

  const uid = $props.id();
</script>

<section aria-labelledby={title ? `${uid}-title` : undefined} data-testid={testid}>
  {#if title || hint}
    <header>
      {#if title}<h2 id="{uid}-title">{title}</h2>{/if}
      {#if hint}<p>{hint}</p>{/if}
    </header>
  {/if}
  <div class="panel">{@render children()}</div>
</section>

<style>
  header { margin-bottom: 12px; }
  h2, p { margin: 0; }
  p { color: var(--mut); }
</style>
