<script lang="ts">
  let { state, label }: { state: 'ok' | 'syncing' | 'problem' | 'down'; label: string } = $props();
</script>

<span class="dot {state}" role="img" aria-label={label} title={label}></span>
