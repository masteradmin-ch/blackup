<script lang="ts">
  import type { Snippet } from 'svelte';

  let {
    variant = 'primary',
    type = 'button',
    disabled = false,
    busy = false,
    keepsFocus = false,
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
    /** Off without the attribute disabled: with that the browser would take the focus from the button that was just pressed. */
    keepsFocus?: boolean;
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

  const off = $derived(disabled || busy);
  function click(e: MouseEvent) {
    if (!off) onclick?.(e);
    else e.preventDefault(); // a submit button
  }
</script>

<button class="btn {variant}" {type} disabled={off && !keepsFocus} aria-disabled={keepsFocus ? off : undefined} aria-busy={busy} aria-label={label} aria-describedby={describedby} aria-expanded={expanded} aria-controls={controls} data-testid={testid} onclick={click}>
  {@render children()}
</button>
