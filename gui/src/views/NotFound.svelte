<script lang="ts">
  import { t } from '../lib/i18n/index.svelte';
  import { href } from '../lib/router.svelte';
</script>

<p>{t('error.kind.not_found')} – <a href={href('/')}>{t('nav.overview')}</a></p>
