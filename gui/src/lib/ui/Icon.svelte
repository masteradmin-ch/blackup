<script module lang="ts">
  /** Paths on a 24 × 24 grid, drawn with a 2 px line. */
  export const ICONS = {
    laptop: 'M5 5h14v10H5zM2 19h20',
    desktop: 'M3 4h18v12H3zM12 16v4M8 20h8',
    server: 'M4 4h16v7H4zM4 13h16v7H4zM8 7.5h.01M8 16.5h.01',
    plus: 'M12 5v14M5 12h14',
    pause: 'M8 5v14M16 5v14',
    play: 'M7 4l13 8-13 8z',
    alert: 'M12 6v8M12 18h.01',
    transfer: 'M8 20V4M4 8l4-4 4 4M16 4v16M12 16l4 4 4-4',
    off: 'M12 3v9M6.3 6.7a8 8 0 1 0 11.4 0',
    dots: 'M6 12h.01M12 12h.01M18 12h.01',
    check: 'M5 13l4 4L19 7',
  } as const;
  export type IconName = keyof typeof ICONS;
</script>

<script lang="ts">
  /** Always decoration: the word next to it, or the control's label, says what it means. */
  let { name, size = 24 }: { name: IconName; size?: number } = $props();
</script>

<svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d={ICONS[name]} />
</svg>

<style>
  svg { flex: none; }
</style>
