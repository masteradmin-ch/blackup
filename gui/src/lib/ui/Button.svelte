<script lang="ts">
  import type { Snippet } from 'svelte';

  let {
    variant = 'primary',
    type = 'button',
    disabled = false,
    busy = false,
    onclick,
    testid,
    children,
  }: {
    variant?: 'primary' | 'secondary' | 'danger';
    type?: 'button' | 'submit';
    disabled?: boolean;
    busy?: boolean;
    onclick?: (e: MouseEvent) => void;
    testid?: string;
    children: Snippet;
  } = $props();
</script>

<button class="btn {variant}" {type} disabled={disabled || busy} aria-busy={busy} data-testid={testid} {onclick}>
  {@render children()}
</button>
