<script lang="ts">
  import type { ApiError } from '../../lib/api';
  import { t, hasKey } from '../../lib/i18n/index.svelte';

  // null renders nothing, so views can write <ErrorText error={err} /> unconditionally
  let { error }: { error: ApiError | null } = $props();
  const heading = $derived.by(() => {
    if (!error) return '';
    const key = `error.kind.${error.kind}`;
    return hasKey(key) ? t(key) : t('error.kind.internal');
  });
</script>

{#if error}
  <p class="error-text" role="alert"><strong>{heading}</strong> {error.message}</p>
{/if}
