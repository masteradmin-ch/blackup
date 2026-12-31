<!-- That blackup is older than this window, with the way to its update. -->
<script lang="ts">
  import { ipc } from '../../lib/ipc';
  import { t } from '../../lib/i18n/index.svelte';
  import { href, reopen } from '../../lib/router.svelte';
  import { connection } from '../../lib/stores/connection.svelte';

  let guiVersion = $state('');
  void ipc.appInfo().then((i) => (guiVersion = i.version)).catch(() => {});
</script>

<p>{t('banner.tooOld.text', { daemon: connection.daemonVersion || '?', gui: guiVersion || '?' })}</p>
<p><a href={href('/updates')} onclick={() => reopen('/updates')}>{t('versions.toUpdates')}</a></p>
