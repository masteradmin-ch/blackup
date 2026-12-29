<!-- The head of the overview: a sign, one sentence, one line, and below it what needs the user. -->
<script lang="ts">
  import type { PoolSummary } from '../../lib/gen/model';
  import { t } from '../../lib/i18n/index.svelte';
  import { needs } from '../../lib/needs.svelte';
  import { pausePhase } from '../../lib/pause';
  import { overallState, overallText, transferText } from '../../lib/poolText';
  import { summary } from '../../lib/stores/connection.svelte';
  import { link, type Link } from '../../lib/stores/link.svelte';
  import type { TrayState } from '../../lib/ipc';
  import Icon, { type IconName } from '../../lib/ui/Icon.svelte';
  import AddLinks from './AddLinks.svelte';
  import NeedsList from './NeedsList.svelte';
  import StartDaemon from './StartDaemon.svelte';
  import TooOldText from './TooOldText.svelte';

  /** null: not known, or only the last known state */
  let { pools }: { pools: PoolSummary[] | null } = $props();

  type View = TrayState | Exclude<Link, 'up'> | 'none' | 'starting';
  const view: View = $derived.by(() => {
    const l = link();
    if (l !== 'up') return l;
    const state = overallState();
    if (state === 'down') return 'connecting'; // connected, the first summary is still to come
    if (state === 'syncing' && pausePhase() === 'starting') return 'starting';
    return state === 'ok' && pools?.length === 0 ? 'none' : state;
  });

  const LOOK: Record<View, { tone: 'ok' | 'sync' | 'warn' | 'off'; icon: IconName; testid?: string }> = {
    ok: { tone: 'ok', icon: 'check' },
    syncing: { tone: 'sync', icon: 'transfer' },
    problem: { tone: 'warn', icon: 'alert' },
    paused: { tone: 'off', icon: 'pause' },
    starting: { tone: 'sync', icon: 'dots' },
    none: { tone: 'off', icon: 'plus' },
    down: { tone: 'off', icon: 'off', testid: 'daemon-down' },
    connecting: { tone: 'off', icon: 'dots', testid: 'daemon-connecting' },
    updating: { tone: 'off', icon: 'dots' },
    tooOld: { tone: 'warn', icon: 'alert', testid: 'daemon-too-old' },
  };
  const look = $derived(LOOK[view]);

  const head = $derived.by(() => {
    switch (view) {
      case 'none': return t('overview.none');
      case 'down': return t('banner.down.title');
      case 'connecting':
      case 'updating': return t('banner.connecting');
      case 'tooOld': return t('banner.tooOld.title');
      default: return overallText(view === 'starting' ? 'syncing' : view); // as in the tray
    }
  });

  const line = $derived.by(() => {
    if (view === 'paused') return t(summary.value?.pause_change === 'stopping' ? 'pause.stopping' : 'status.pausedHint');
    if (view === 'starting') return t('pause.startingHint');
    if (view === 'problem' && pausePhase() === 'starting') return t('pause.startingLine');
    if (view === 'problem' && pausePhase() === 'failed') return t('pause.notStartedLine');
    if (view === 'none') return t('overview.noneHint');
    if (view === 'ok' && needs.askingHub) return t('status.askingHub');
    return pools && (view === 'ok' || view === 'syncing' || view === 'problem') ? transferText(pools, view) : '';
  });
  const showNeeds = $derived(needs.items.length > 0 && (view === 'problem' || view === 'paused'));
</script>

<div class="panel box" data-testid="status-box">
  <div class="hero {look.tone}" data-testid={look.testid}>
    <span class="sign"><Icon name={look.icon} size={30} /></span>
    <div class="say" data-testid="overall">
      <div role="status"><h1>{head}</h1></div>
      {#if line}{' '}<p>{line}</p>{/if}
    </div>
    {#if view === 'none'}<AddLinks />{/if}
    {#if view === 'down'}<StartDaemon />{/if}
    {#if view === 'tooOld'}<TooOldText />{/if}
  </div>
  {#if showNeeds}<div class="needs"><NeedsList /></div>{/if}
</div>

<style>
  .box { overflow: hidden; }
  .hero { display: flex; flex-direction: column; align-items: center; gap: 12px; padding: 30px 20px 28px; border-top: 6px solid var(--mut); text-align: center; }
  .sign { display: grid; place-items: center; width: 52px; height: 52px; background: var(--mut); color: var(--panel); }
  .ok { border-color: var(--ok); }
  .ok .sign { background: var(--ok); }
  .sync { border-color: var(--sync); }
  .sync .sign { background: var(--sync); }
  .warn { border-color: var(--warn); }
  .warn .sign { background: var(--warn); }
  .say { max-width: 100%; overflow-wrap: anywhere; }
  h1 { margin: 0; font-size: 34px; letter-spacing: -0.02em; }
  .hero :global(p) { margin: 0; color: var(--mut); }
  .say p { margin-top: 6px; }
  .hero :global(.field) { width: min(460px, 100%); margin: 12px 0 0; text-align: left; }
  .hero :global(.error-text) { color: var(--warn); }
  .needs { padding: 0; }
</style>
