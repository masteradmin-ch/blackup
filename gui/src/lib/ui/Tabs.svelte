<script lang="ts">
  let { tabs, current, label, panel }: {
    /** testid: "tab-<id>" if not given */
    tabs: { id: string; label: string; href: string; testid?: string }[];
    current: string;
    /** Accessible name of the row. */
    label?: string;
    /** ID of the element with role tabpanel; label that one by "<panel>-tab-<current>". */
    panel?: string;
  } = $props();

  const els: HTMLAnchorElement[] = $state([]);
  // One tab is in the tab order: the focused one, else the current one.
  let focused = $state<string | null>(null);
  const stop = $derived([focused, current].find((id) => tabs.some((x) => x.id === id)) ?? tabs[0]?.id);

  // Arrow keys only move the focus: a tab may ask the hub, so it opens on Enter or Space.
  function key(e: KeyboardEvent, i: number) {
    if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    const last = tabs.length - 1;
    const to = { ArrowRight: i === last ? 0 : i + 1, ArrowLeft: i === 0 ? last : i - 1, Home: 0, End: last }[e.key];
    if (to !== undefined) els[to]?.focus();
    else if (e.key === ' ') els[i]?.click();
    else return;
    e.preventDefault();
  }
</script>

<div class="tabs" role="tablist" aria-label={label}>
  {#each tabs as x, i (x.id)}
    <a
      bind:this={els[i]}
      role="tab"
      id={panel && `${panel}-tab-${x.id}`}
      aria-controls={x.id === current ? panel : undefined}
      href={x.href}
      aria-selected={x.id === current}
      tabindex={x.id === stop ? 0 : -1}
      data-testid={x.testid ?? `tab-${x.id}`}
      onfocus={() => (focused = x.id)}
      onblur={() => (focused = null)}
      onkeydown={(e) => key(e, i)}
    >{x.label}</a>
  {/each}
</div>

<style>
  .tabs { display: flex; flex-wrap: wrap; gap: 4px 20px; border-bottom: 1px solid var(--line); }
  a { display: inline-flex; align-items: center; min-height: 44px; border-bottom: 3px solid transparent; color: var(--mut); font-weight: 600; text-decoration: none; }
  a:hover { color: var(--ink); }
  a[aria-selected='true'] { color: var(--ink); border-color: var(--acc); }
</style>
