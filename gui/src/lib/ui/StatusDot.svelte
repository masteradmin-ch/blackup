<script lang="ts">
  import type { TrayState } from '../ipc';

  let { state, label }: { state: TrayState; label: string } = $props();
</script>

<span class="dot {state}" role="img" aria-label={label} title={label}></span>
