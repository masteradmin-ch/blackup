<script lang="ts">
  import { route } from './lib/router.svelte';
  import DaemonBanner from './views/parts/DaemonBanner.svelte';
  import NotesBar from './views/parts/NotesBar.svelte';
  import Sidebar from './views/parts/Sidebar.svelte';
  import Overview from './views/Overview.svelte';
  import AddPool from './views/AddPool.svelte';
  import PoolDetail from './views/PoolDetail.svelte';
  import Invite from './views/Invite.svelte';
  import HubBackup from './views/HubBackup.svelte';
  import Notifications from './views/Notifications.svelte';
  import Settings from './views/Settings.svelte';
  import NotFound from './views/NotFound.svelte';

  let main: HTMLElement;
  let first = true;

  // A new page starts at its top, and the next Tab leads into it. Not when the
  // focus is still on something in the page, for example on one of its tabs.
  $effect(() => {
    void route.current;
    if (first) {
      first = false;
      return;
    }
    const at = document.activeElement;
    if (at !== main && main.contains(at)) return;
    main.focus({ preventScroll: true });
    document.documentElement.scrollTop = 0;
  });
</script>

<div class="app">
  <Sidebar />
  <div class="content">
    {#if route.current.name !== 'overview'}<DaemonBanner />{/if}
    <NotesBar />
    <main bind:this={main} tabindex="-1">
      {#if route.current.name === 'overview'}
        <Overview />
      {:else if route.current.name === 'add'}
        <AddPool way={route.current.way} />
      {:else if route.current.name === 'pool'}
        {@const { ref, tab, part, path } = route.current}
        <!-- one page for all tabs: the focus stays on them -->
        {#key ref}<PoolDetail {ref} {tab} {part} {path} />{/key}
      {:else if route.current.name === 'invite'}
        {#key route.current.ref}<Invite ref={route.current.ref} />{/key}
      {:else if route.current.name === 'hub'}
        <HubBackup />
      {:else if route.current.name === 'messages'}
        <!-- one page for all tabs: what is typed under "Where messages go" stays -->
        <Notifications tab={route.current.tab} />
      {:else if route.current.name === 'settings'}
        <Settings section={route.current.section} />
      {:else}
        <NotFound />
      {/if}
    </main>
  </div>
</div>

<style>
  .app { display: grid; grid-template-columns: 240px minmax(0, 1fr); align-items: start; }
  .content { display: flex; flex-direction: column; gap: 24px; width: 100%; max-width: 992px; margin: 0 auto; padding: 28px clamp(16px, 3.5vw, 36px); }
  main { min-width: 0; }
  /* it only takes the focus so that Tab goes on from here */
  main:focus { outline: none; }
</style>
