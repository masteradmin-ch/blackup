<script lang="ts">
  import { route, href } from './lib/router.svelte';
  import { t } from './lib/i18n/index.svelte';
  import DaemonBanner from './views/parts/DaemonBanner.svelte';
  import NotesBar from './views/parts/NotesBar.svelte';
  import Overview from './views/Overview.svelte';
  import PoolDetail from './views/PoolDetail.svelte';
  import CreatePool from './views/CreatePool.svelte';
  import JoinPool from './views/JoinPool.svelte';
  import Invite from './views/Invite.svelte';
  import PoolSettings from './views/PoolSettings.svelte';
  import Versions from './views/Versions.svelte';
  import PoolActivity from './views/PoolActivity.svelte';
  import Traffic from './views/Traffic.svelte';
  import Backup from './views/Backup.svelte';
  import Notifications from './views/Notifications.svelte';
  import Device from './views/Device.svelte';
  import GuiSettings from './views/GuiSettings.svelte';
  import { summary } from './lib/stores/connection.svelte';
  import NotFound from './views/NotFound.svelte';
</script>

<header>
  <nav>
    <a href={href('/')} data-testid="nav-overview">{t('nav.overview')}</a>
    <a href={href('/create')} data-testid="nav-create">{t('nav.create')}</a>
    <a href={href('/join')} data-testid="nav-join">{t('nav.join')}</a>
    <a href={href('/traffic')} data-testid="nav-traffic">{t('nav.traffic')}</a>
    <a href={href('/backup')} data-testid="nav-backup">{t('nav.backup')}</a>
    <a href={href('/notifications')} data-testid="nav-notifications">{t('nav.notifications')}{#if (summary.value?.alarms_unacked ?? 0) > 0} <span class="badge" data-testid="nav-notifications-badge">{summary.value?.alarms_unacked}</span>{/if}</a>
    <a href={href('/device')} data-testid="nav-device">{t('nav.device')}</a>
    <a href={href('/settings')} data-testid="nav-settings">{t('nav.settings')}</a>
  </nav>
</header>
<DaemonBanner />
<NotesBar />
<main>
  {#if route.current.name === 'overview'}
    <Overview />
  {:else if route.current.name === 'pool'}
    {#key route.current.ref}<PoolDetail ref={route.current.ref} />{/key}
  {:else if route.current.name === 'create'}
    <CreatePool />
  {:else if route.current.name === 'join'}
    <JoinPool />
  {:else if route.current.name === 'invite'}
    {#key route.current.ref}<Invite ref={route.current.ref} />{/key}
  {:else if route.current.name === 'pool-settings'}
    {#key route.current.ref}<PoolSettings id={route.current.ref} />{/key}
  {:else if route.current.name === 'pool-activity'}
    {#key route.current.ref}<PoolActivity id={route.current.ref} />{/key}
  {:else if route.current.name === 'pool-versions'}
    {#key route.current.ref}<Versions id={route.current.ref} />{/key}
  {:else if route.current.name === 'traffic'}
    <Traffic />
  {:else if route.current.name === 'backup'}
    <Backup />
  {:else if route.current.name === 'notifications'}
    <Notifications />
  {:else if route.current.name === 'device'}
    <Device />
  {:else if route.current.name === 'settings'}
    <GuiSettings />
  {:else}
    <NotFound />
  {/if}
</main>

<style>
  header { border-bottom: 1px solid var(--line); padding: 0.5rem 1rem; }
  nav { display: flex; gap: 1rem; }
  .badge { background: var(--problem); color: #fff; border-radius: 999px; padding: 0 0.4em; font-size: 0.8em; }
  main { padding: 1rem; max-width: 60rem; }
</style>
