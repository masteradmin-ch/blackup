<script lang="ts">
  import { flushSync, untrack, type Snippet } from 'svelte';
  import { isTab } from '../focus';
  import Icon from './Icon.svelte';

  let { label, items, onpick, note, disabled = false, class: cls = 'btn', testid, children }: {
    /** Name of the button and the menu; also the button's text without children. */
    label: string;
    /** checked: for a choice, whether it is the current one. */
    items: { id: string; label: string; checked?: boolean }[];
    onpick: (id: string) => void;
    /** A line below the entries that says what they are about. */
    note?: string;
    disabled?: boolean;
    /** Global class of the button. */
    class?: string;
    testid?: string;
    children?: Snippet;
  } = $props();

  const GAP = 4;
  const uid = $props.id();
  let open = $state(false);
  let place = $state('');
  let trigger = $state<HTMLButtonElement | null>(null);
  let menu = $state<HTMLDivElement | null>(null);

  const entries = () => [...(menu?.querySelectorAll<HTMLElement>('[role^=menuitem]') ?? [])];
  const focusEntry = (i: number) => entries().at(i)?.focus({ preventScroll: true });

  function show(first: number) {
    flushSync(() => (open = true));
    position();
    focusEntry(first);
  }

  // Placed in the window, not in the page: a box that scrolls sideways would
  // cut it off. It follows its button when the page scrolls.
  function position() {
    if (!trigger || !menu) return;
    const at = trigger.getBoundingClientRect();
    const below = innerHeight - at.bottom - 2 * GAP;
    const up = menu.scrollHeight + 2 > below && at.top > innerHeight - at.bottom;
    const left = Math.max(GAP, Math.min(at.left, innerWidth - menu.offsetWidth - GAP));
    place = `left:${left}px;`
      + (up ? `bottom:${innerHeight - at.top + GAP}px;max-height:${at.top - 2 * GAP}px` : `top:${at.bottom + GAP}px;max-height:${below}px`);
  }

  function close() {
    open = false;
    trigger?.focus({ preventScroll: true });
  }

  function triggerKey(e: KeyboardEvent) {
    if (disabled || open || (e.key !== 'ArrowDown' && e.key !== 'ArrowUp')) return;
    e.preventDefault();
    show(e.key === 'ArrowDown' ? 0 : -1);
  }

  function menuKey(e: KeyboardEvent) {
    if (isTab(e)) {
      close(); // the browser moves on from the button
      return;
    }
    const all = entries();
    const i = all.indexOf(document.activeElement as HTMLElement);
    if (e.key === 'Escape') close();
    else if (e.key === 'ArrowDown') focusEntry((i + 1) % all.length);
    else if (e.key === 'ArrowUp') focusEntry(i <= 0 ? -1 : i - 1);
    else if (e.key === 'Home') focusEntry(0);
    else if (e.key === 'End') focusEntry(-1);
    else return;
    e.preventDefault();
    e.stopPropagation(); // Escape must not also close a dialog around the menu
  }

  // e.g. an action started elsewhere: its entries must not stay on offer
  $effect(() => {
    if (!disabled || !untrack(() => open)) return;
    if (menu?.contains(document.activeElement)) close();
    else open = false;
  });

  // an entry that is gone takes the focus with it
  let inMenu = false;
  $effect.pre(() => {
    void items;
    inMenu = !!untrack(() => menu)?.contains(document.activeElement);
  });
  $effect(() => {
    void items;
    if (inMenu && open && !menu?.contains(document.activeElement)) focusEntry(0);
  });

  function pick(id: string) {
    if (disabled) return; // the effect above may not have run yet
    close(); // first, so that the action may move the focus
    onpick(id);
  }

  const inside = (e: Event) => [trigger, menu].some((el) => el?.contains(e.target as Node));
  function leave(e: Event) {
    if (open && !inside(e)) open = false;
  }
</script>

<svelte:window onpointerdown={leave} onscrollcapture={position} onresize={position} />

<button
  bind:this={trigger}
  type="button"
  class={cls}
  aria-disabled={disabled}
  aria-haspopup="menu"
  aria-expanded={open}
  aria-controls={open ? `${uid}-menu` : undefined}
  aria-label={children ? label : undefined}
  data-testid={testid}
  onclick={() => { if (!disabled) open ? close() : show(0); }}
  onkeydown={triggerKey}
>{#if children}{@render children()}{:else}{label}{/if}</button>
{#if open}
  <div bind:this={menu} class="menu" style={place}>
    <div id="{uid}-menu" role="menu" aria-label={label} aria-describedby={note ? `${uid}-note` : undefined} tabindex="-1" onkeydown={menuKey}>
    {#each items as item (item.id)}
      <button
        type="button"
        role={item.checked === undefined ? 'menuitem' : 'menuitemradio'}
        aria-checked={item.checked}
        tabindex="-1"
        onclick={() => pick(item.id)}
      >{item.label}{#if item.checked}<Icon name="check" size={18} />{/if}</button>
    {/each}
    </div>
    {#if note}<p id="{uid}-note">{note}</p>{/if}
  </div>
{/if}

<style>
  .menu { position: fixed; z-index: 10; width: 260px; max-width: calc(100vw - 8px); overflow-y: auto; padding: 8px; background: var(--panel); color: var(--ink); border: 1px solid var(--line); border-radius: var(--r2); box-shadow: 0 12px 32px rgb(0 0 0 / 0.22); }
  p { margin: 0; padding: 8px 12px; color: var(--mut); font-size: 13px; }
  .menu button { display: flex; align-items: center; justify-content: space-between; gap: 8px; width: 100%; min-height: 44px; padding: 0 12px; border: 0; border-radius: var(--r); background: none; color: inherit; text-align: left; cursor: pointer; }
  .menu button:hover { background: var(--bg); }
  .menu button:focus-visible { outline-offset: -3px; }
</style>
