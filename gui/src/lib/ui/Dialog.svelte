<script lang="ts">
  import type { Snippet } from 'svelte';
  import { focusPage } from '../focus';

  let { open, title, onclose, children, actions }: {
    open: boolean;
    title: string;
    onclose: () => void;
    children: Snippet;
    actions?: Snippet;
  } = $props();

  const uid = $props.id();
  let el = $state<HTMLDivElement | null>(null);

  let opener: Element | null = null;
  $effect.pre(() => {
    if (open) opener = document.activeElement;
  });
  $effect(() => {
    if (!open) return;
    el?.focus();
    return giveBack;
  });
  /** To the button that opened it. If that is gone or off, to the page, but only after the views had their turn. */
  function giveBack() {
    if (document.activeElement !== opener && opener instanceof HTMLElement && opener !== document.body) opener.focus();
    setTimeout(focusPage);
  }

  const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex="0"]';

  // On the window: the focus may be nowhere, after a click on the text or when its button went off.
  // A <dialog> would hold it too, but not in such a case, and Escape would close it by itself.
  function key(e: KeyboardEvent) {
    if (!open || !el) return;
    if (e.key === 'Escape') onclose();
    if (e.key !== 'Tab') return;
    const all = [...el.querySelectorAll<HTMLElement>(FOCUSABLE)];
    const at = all.indexOf(document.activeElement as HTMLElement);
    const inside = e.shiftKey ? at > 0 : at >= 0 && at < all.length - 1;
    if (inside) return; // the browser goes to the next one
    e.preventDefault();
    (all.at(e.shiftKey ? -1 : 0) ?? el).focus();
  }
</script>

<svelte:window onkeydown={key} />

{#if open}
  <div class="backdrop">
    <div class="dialog" bind:this={el} role="dialog" aria-modal="true" aria-labelledby="{uid}-title" tabindex="-1">
      <h2 id="{uid}-title">{title}</h2>
      {@render children()}
      {#if actions}<div class="actions">{@render actions()}</div>{/if}
    </div>
  </div>
{/if}
