<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
  import { focusPage, isTab } from '../focus';
  import Phrase from './Phrase.svelte';

  let { open, title, describedby, first, wide = false, onclose, children, actions }: {
    open: boolean;
    /** A sentence with names in it is one for Phrase. */
    title: string | ((mark: (name: string) => string) => string);
    /** ID of what is read out with the title. */
    describedby?: string;
    /** Selector of what has the focus at first; without it the dialog itself. */
    first?: string;
    /** For more text than a sentence or two. */
    wide?: boolean;
    onclose: () => void;
    children: Snippet;
    actions?: Snippet;
  } = $props();

  const uid = $props.id();
  let el = $state<HTMLDivElement | null>(null);

  // a value of its own: other props that change must not open it again
  const shown = $derived(open);
  let opener: Element | null = null;
  $effect.pre(() => {
    if (shown) opener = document.activeElement;
  });
  $effect(() => {
    if (!shown) return;
    const at = untrack(() => first && el?.querySelector<HTMLElement>(first));
    (at || el)?.focus({ preventScroll: true });
    return giveBack;
  });
  /** To the button that opened it. If that is gone or off, to the page, but only after the views had their turn. */
  function giveBack() {
    if (document.activeElement !== opener && opener instanceof HTMLElement && opener !== document.body) opener.focus();
    setTimeout(focusPage);
  }

  const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex="0"]';

  // On the window: the focus may be nowhere, after a click on the text or when its button went off.
  // A <dialog> would hold it too, but not in such a case, and Escape would close it by itself.
  function key(e: KeyboardEvent) {
    if (!open || !el) return;
    if (e.key === 'Escape') onclose();
    if (!isTab(e)) return;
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
    <div class={['dialog', wide && 'wide']} bind:this={el} role="dialog" aria-modal="true" aria-labelledby="{uid}-title" aria-describedby={describedby} tabindex="-1">
      <h2 id="{uid}-title">{#if typeof title === 'string'}{title}{:else}<Phrase text={title} />{/if}</h2>
      {@render children()}
      {#if actions}<div class="actions">{@render actions()}</div>{/if}
    </div>
  </div>
{/if}
