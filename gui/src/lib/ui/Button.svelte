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
    describedby,
    expanded,
    controls,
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
    /** ID of what says more about it, for a button that stands in many rows. */
    describedby?: string;
    /** Whether what it opens (the element with the ID controls) is open. */
    expanded?: boolean;
    controls?: string;
    children: Snippet;
  } = $props();
</script>

<button class="btn {variant}" {type} disabled={disabled || busy} aria-busy={busy} aria-label={label} aria-describedby={describedby} aria-expanded={expanded} aria-controls={controls} data-testid={testid} {onclick}>
  {@render children()}
</button>
