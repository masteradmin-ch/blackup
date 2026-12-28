<script lang="ts">
  import type { Snippet } from 'svelte';

  let {
    variant = 'primary',
    type = 'button',
    disabled = false,
    busy = false,
    onclick,
    testid,
    label,
    children,
  }: {
    variant?: 'primary' | 'secondary' | 'danger';
    type?: 'button' | 'submit';
    disabled?: boolean;
    busy?: boolean;
    onclick?: (e: MouseEvent) => void;
    testid?: string;
    /** Accessible name, if the text alone is not enough; it must contain the text. */
    label?: string;
    children: Snippet;
  } = $props();
</script>

<button class="btn {variant}" {type} disabled={disabled || busy} aria-busy={busy} aria-label={label} data-testid={testid} {onclick}>
  {@render children()}
</button>
