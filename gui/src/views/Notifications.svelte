<!-- What this device and the hub report: now, earlier, and where else it is sent. -->
<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
  import { t, formatDate } from '../lib/i18n/index.svelte';
  import { ApiError, notifyHistory, notifyAck, notifySet, toApiError } from '../lib/api';
  import { parseDuration, durationInput } from '../lib/duration';
  import { alarmsStore } from '../lib/stores/alarms.svelte';
  import { currentOf } from '../lib/stores/current.svelte';
  import { knowAlarms, needs } from '../lib/needs.svelte';
  import { href, MESSAGE_TABS, type MessagesTab } from '../lib/router.svelte';
  import { poolsStore } from '../lib/stores/pools.svelte';
  import { topicStore, type TopicStore } from '../lib/stores/topics.svelte';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import type { AlarmView } from '../lib/gen/model';
  import { alarmTarget, isHint, isOpen } from '../lib/alarms';
  import { alarmFolder, alarmText, alarmTitle } from '../lib/alarmText';
  import { FOLDER_GONE, FOLDER_REFUSED, ipc } from '../lib/ipc';
  import { shownName, shownText } from '../lib/shownName';
  import Button from '../lib/ui/Button.svelte';
  import Banner from '../lib/ui/Banner.svelte';
  import Field from '../lib/ui/Field.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import Tabs from '../lib/ui/Tabs.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import ChannelForm from './ChannelForm.svelte';

  let { tab = 'now' }: { tab?: MessagesTab } = $props();

  const uid = $props.id();
  const panel = `${uid}-panel`;
  let panelEl: HTMLElement;
  const tabs = $derived(MESSAGE_TABS.map((k) => ({
    id: k, label: t(`notify.tab.${k}`), href: href(`/notifications${k === 'now' ? '' : `/${k}`}`),
  })));

  type History = Awaited<ReturnType<typeof notifyHistory>>;
  // reloads on the `alarms` topic; the desktop glue's 5-min tick reloads that topic for the hub's alarms
  const st = alarmsStore();
  // joining the store the desktop glue already holds: fetch fresh (hub) alarms now, not at the next tick
  if (!st.loading && connection.state === 'up') void st.reload();
  let hist = $state<TopicStore<History> | null>(null); // created when "Earlier" opens, it asks the hub
  // the hub's alarms come from where overview and badge take them; without the desktop glue nobody else passes them on
  $effect.pre(() => { if (st.value) knowAlarms(st.value); });
  const pools = poolsStore(); // which pools have a page here
  $effect(() => () => {
    pools.dispose();
    st.dispose();
    hist?.dispose();
  });
  $effect(() => {
    if (tab === 'earlier' && !untrack(() => hist)) hist = topicStore('alarms', () => notifyHistory());
  });
  const current = currentOf(() => st);
  const histCurrent = currentOf(() => hist);

  let busy = $state(false);
  /** row: its rowId, or 'all' */
  let ackFailed = $state.raw<{ row: string; error: ApiError } | null>(null);
  /** "Acknowledge all" worked here, but not on the hub: why. */
  let hubNotAcked = $state('');
  let generalError = $state<ApiError | null>(null);

  // General settings are filled once; later reloads must not overwrite what the user typed.
  let general = $state({ alarm_after_s: '', disk_min_free_pct: '', remind_s: '' });
  let generalErrors = $state<Record<string, string>>({});
  let generalFilled = { alarm_after_s: '', disk_min_free_pct: '', remind_s: '' }; // what the fields were last filled from
  let generalSaved = $state(false);
  $effect(() => {
    const v = st.value;
    if (!v) return;
    const fresh = { alarm_after_s: durationInput(v.alarm_after_s), disk_min_free_pct: String(v.disk_min_free_pct), remind_s: durationInput(v.remind_s) };
    untrack(() => {
      // untouched fields follow the reload; edited ones keep the input
      for (const k of Object.keys(fresh) as (keyof typeof fresh)[]) if (general[k] === generalFilled[k]) general[k] = fresh[k];
      generalFilled = fresh;
    });
  });

  const newestFirst = (a: AlarmView, b: AlarmView) => Date.parse(b.raised) - Date.parse(a.raised);
  const openFirst = (a: AlarmView, b: AlarmView) => Number(!!a.acked) - Number(!!b.acked) || newestFirst(a, b);
  /** Unique in the list. The IDs are random; only they are sent, and the daemon looks on this device first. */
  const rowId = (a: AlarmView) => `${a.on_hub ? 'hub' : 'here'}:${a.id}`;
  // The last good status stays so the channel forms keep their input; the alarm lists are hidden under an error.
  const lastGood = $derived(st.value);
  const status = $derived(st.error ? null : st.value);
  // after a change of the hub the last answer is about the old one
  const asking = $derived(connection.state === 'up' && needs.askingHub);
  const hubError = $derived(needs.askingHub ? '' : status?.hub_error ?? '');
  const active = $derived(status ? [...status.alarms.filter((a) => !a.on_hub && !a.resolved), ...needs.hubAlarms].sort(openFirst) : []);
  const groups = $derived([
    { id: 'alarms', title: t('notify.alarms'), hint: '', list: active.filter((a) => !isHint(a)) },
    { id: 'hints', title: t('notify.hints'), hint: t('notify.hintsHint'), list: active.filter(isHint) },
  ].filter((g) => g.list.length > 0));
  const cannotAck = (a: AlarmView) => !!a.on_hub && needs.hubKept;
  // what is not over yet is under "Now"
  const history = $derived(hist && !hist.error && hist.value ? hist.value.alarms.filter((a) => a.resolved).sort(newestFirst) : null);

  async function ack(row: string, req: { id?: string; all?: boolean }) {
    if (busy) return;
    busy = true;
    ackFailed = null;
    hubNotAcked = '';
    try {
      hubNotAcked = (await notifyAck(req)).hubError;
      await st.reload();
      void hist?.reload();
    } catch (e) {
      ackFailed = { row, error: toApiError(e) };
    } finally {
      busy = false;
    }
    // the button that had the focus is gone, or was off meanwhile
    const at = document.activeElement;
    if (!at || at === document.body) panelEl?.focus({ preventScroll: true });
  }

  /** Why the folder with kept files did not open, at its message. */
  let openFailed = $state.raw<{ folder: string; text: string } | null>(null);
  let opening = $state('');
  async function openFolder(folder: string) {
    if (opening) return;
    opening = folder;
    openFailed = null;
    try {
      await ipc.openKeptFolder(folder);
    } catch (e) {
      const { code, message } = toApiError(e);
      openFailed = {
        folder, text: code === FOLDER_GONE ? t('notify.openFolder.gone') : code === FOLDER_REFUSED ? t('notify.openFolder.refused')
          : t('notify.openFolder.failed', { error: shownText(message) }),
      };
    } finally {
      opening = '';
    }
  }

  async function saveGeneral() {
    if (busy) return;
    generalSaved = false;
    const errs: Record<string, string> = {};
    const after = parseDuration(general.alarm_after_s);
    const remind = parseDuration(general.remind_s);
    const disk = /^\d+$/.test(general.disk_min_free_pct.trim()) ? Number(general.disk_min_free_pct.trim()) : null;
    if (after === null) errs.alarm_after_s = t('backup.badDuration');
    if (remind === null) errs.remind_s = t('backup.badDuration');
    if (disk === null) errs.disk_min_free_pct = t('form.wholeNumber');
    generalErrors = errs;
    if (after === null || remind === null || disk === null) return;
    busy = true;
    const sent = { ...general };
    try {
      await notifySet({ alarm_after_s: after, disk_min_free_pct: disk, remind_s: remind });
      generalError = null;
      generalSaved = true;
      generalFilled = sent; // clean now: the reload below brings the canonical text, but not over what was typed meanwhile
      await st.reload();
    } catch (e) {
      generalError = toApiError(e);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet failed(store: TopicStore<unknown> | null)}
  {#if store?.error}
    <ErrorText error={store.error} />
    <div><Button variant="secondary" onclick={() => void store.reload()} busy={store.loading} disabled={connection.state !== 'up'}>{t('common.retry')}</Button></div>
  {/if}
{/snippet}

<!-- that there is nothing is known only from a current answer -->
{#snippet none(isCurrent: boolean, text: string)}
  <p class="muted">{isCurrent ? text : connection.state === 'up' ? t('common.loading') : t('board.unknown')}</p>
{/snippet}

{#snippet hubMissing(kept: boolean, error: string)}
  <Banner kind="info" title={t('notify.hub.title')} testid="hub-missing">
    <p class="wrap">{kept ? t('notify.hub.kept') : t('notify.hub.missing')} <span class="muted"><bdi>{error}</bdi></span></p>
  </Banner>
{/snippet}

{#snippet message(a: AlarmView, id: string, meta: string[], action: Snippet<[AlarmView]> | null)}
  <div class="what" {id}>
    <strong><bdi>{alarmTitle(a)}</bdi></strong>
    <p class="muted">{#each meta as part, i (i)}{i > 0 ? ' ' : ''}<span class="whole">{i > 0 ? '· ' : ''}{part}</span>{/each}</p>
    {#if alarmText(a)}<p><bdi>{alarmText(a)}</bdi></p>{/if}
    {#if alarmFolder(a)}<p class="muted"><bdi>{shownName(alarmFolder(a))}</bdi></p>{/if}
  </div>
  {@render action?.(a)}
{/snippet}

{#snippet ackPart(a: AlarmView)}
  {@const to = alarmTarget(a, pools.value ?? [])}
  <!-- one on the hub is not on this device -->
  {@const folder = a.on_hub ? '' : alarmFolder(a)}
  <div class="acts">
    {#if to}<a class={['btn', { primary: isOpen(a) }]} href={href(to.path)} aria-describedby="{uid}-{rowId(a)}">{t(to.label)}</a>{/if}
    {#if folder}<Button variant="secondary" onclick={() => void openFolder(folder)} busy={opening === folder} disabled={!!opening} keepsFocus describedby="{uid}-{rowId(a)}" testid="open-folder">{t('notify.openFolder')}</Button>{/if}
    {#if a.acked}
      <span class="muted">{t('notify.acked')}</span>
    {:else if cannotAck(a)}
      <span class="muted">{t('notify.lastKnown')}</span>
    {:else}
      <Button variant="secondary" onclick={() => void ack(rowId(a), { id: a.id })} disabled={busy || !canAct()} describedby="{uid}-{rowId(a)}">{t('notify.ack')}</Button>
    {/if}
  </div>
  {#if !a.acked && !cannotAck(a) && ackFailed?.row === rowId(a)}<div class="failed"><ErrorText error={ackFailed.error} /></div>{/if}
  {#if folder && openFailed?.folder === folder}<p class="failed error-text" role="alert">{openFailed.text}</p>{/if}
{/snippet}

<section class="page">
  <h1>{t('notify.title')}</h1>
  <Tabs {tabs} current={tab} label={t('notify.tabs')} {panel} />

  <div id={panel} class="part" role="tabpanel" aria-labelledby="{panel}-tab-{tab}" tabindex="-1" bind:this={panelEl}>
    {#if tab !== 'earlier'}
      {@render failed(st)}
      {#if !lastGood && !st.error}{@render none(false, '')}{/if}
      {#if status?.config_error}<Banner kind="error" title={t('notify.configError')}><p class="wrap">{status.config_error}</p></Banner>{/if}
    {/if}

    {#if tab === 'now' && status}
      {#if hubError}{@render hubMissing(needs.hubKept, hubError)}{/if}
      {#if asking}<p class="muted">{t('status.askingHub')}</p>{/if}
      {#if active.length === 0}
        {#if !asking}{@render none(current(), hubError ? t('notify.noAlarmsHere') : t('notify.noAlarms'))}{/if}
      {:else}
        {#if connection.state !== 'up'}<p class="muted" data-testid="last-known">{t('notify.stale')}</p>{/if}
        {#if active.some((a) => !a.acked && !cannotAck(a))}
          <div class="bar">
            <p class="muted">{t('notify.ackHint')}</p>
            <Button variant="secondary" onclick={() => void ack('all', { all: true })} busy={busy} disabled={busy || !canAct()}>{t('notify.ackAll')}</Button>
          </div>
          {#if ackFailed?.row === 'all'}<ErrorText error={ackFailed.error} />{/if}
          <!-- not when the box above says it already -->
          {#if hubNotAcked && !hubError}<p class="error-text" role="alert">{t('notify.hub.notAcked')} <bdi>{hubNotAcked}</bdi></p>{/if}
        {/if}
        {#each groups as g (g.id)}
          <section aria-labelledby="{uid}-{g.id}">
            <h2 id="{uid}-{g.id}">{g.title}</h2>
            {#if g.hint}<p class="muted">{g.hint}</p>{/if}
            <ul class="list" role="list">
              {#each g.list as a (rowId(a))}
                <li class:acked={!!a.acked}>
                  <span class={['dot', isOpen(a) ? 'problem' : 'down']} aria-hidden="true"></span>
                  {@render message(a, `${uid}-${rowId(a)}`, [t(a.on_hub ? 'notify.onHub' : 'notify.onThis'), t('notify.raised', { when: formatDate(a.raised) })], ackPart)}
                </li>
              {/each}
            </ul>
          </section>
        {/each}
      {/if}
    {:else if tab === 'earlier'}
      {@render failed(hist)}
      {#if hist?.value && !hist.error && hist.value.hubError && !needs.askingHub}{@render hubMissing(false, hist.value.hubError)}{/if}
      {#if asking}<p class="muted">{t('status.askingHub')}</p>{/if}
      {#if history && history.length > 0}
        {#if connection.state !== 'up'}<p class="muted" data-testid="last-known">{t('notify.stale')}</p>{/if}
        <ul class="list" role="list">
          {#each history as a (rowId(a) + a.raised)}
            <li>
              {@render message(a, `${uid}-old-${rowId(a)}-${a.raised}`, [
                ...(isHint(a) ? [t('notify.hint')] : []), t(a.on_hub ? 'notify.onHub' : 'notify.onThis'),
                t('notify.raised', { when: formatDate(a.raised) }), t('notify.resolved', { when: formatDate(a.resolved!) }),
              ], null)}
            </li>
          {/each}
        </ul>
      {:else if !hist?.error && !asking}
        {@render none(histCurrent(), hist?.value?.hubError ? t('notify.noHistoryHere') : t('notify.noHistory'))}
      {/if}
    {/if}

    <!-- stays when another tab is open, with what is typed in it -->
    {#if lastGood}
      <div class="part" hidden={tab !== 'channels'}>
        <p class="muted">{t('notify.channelsHint')}</p>
        <div class="panel">
          {#each lastGood.channels as c (c.name)}<ChannelForm channel={c} targetCode={lastGood.target_codes?.[c.name]} stale={!!st.error || connection.state !== 'up'} onchanged={() => void st.reload()} />{/each}
        </div>
        <div class="when"><Panel title={t('notify.general')}>
          <div class="general" oninput={() => (generalSaved = false)}>
            <div class="fields">
            <Field id="alarm_after_s" label={t('notify.field.alarm_after_s')} hint={t('notify.hint.alarm_after_s')} bind:value={general.alarm_after_s} error={generalErrors.alarm_after_s ?? ''} />
            <Field id="disk_min_free_pct" label={t('notify.field.disk_min_free_pct')} hint={t('notify.hint.disk_min_free_pct')} bind:value={general.disk_min_free_pct} error={generalErrors.disk_min_free_pct ?? ''} />
            <Field id="remind_s" label={t('notify.field.remind_s')} hint={t('notify.hint.remind_s')} bind:value={general.remind_s} error={generalErrors.remind_s ?? ''} />
            </div>
            <div class="bar start">
              <Button testid="general-save" onclick={() => void saveGeneral()} busy={busy} disabled={busy || !!st.error || !canAct()}>{t('notify.saveChannel')}</Button>
              {#if generalSaved}<p role="status">{t('notify.saved')}</p>{/if}
            </div>
            <ErrorText error={generalError} />
          </div>
        </Panel></div>
      </div>
    {/if}
  </div>
</section>

<style>
  .page, .part { display: flex; flex-direction: column; gap: 24px; }
  .part { gap: 14px; }
  .part[hidden] { display: none; }
  /* it only takes the focus when a button is gone */
  .part:focus { outline: none; }
  h1, h2, p, .page :global(.error-text) { margin: 0; }
  .page :global(.error-text) { color: var(--warn); overflow-wrap: anywhere; }
  .muted { color: var(--mut); }
  .wrap { overflow-wrap: anywhere; }
  .bar { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .bar p { flex: 1 1 260px; }
  .bar.start p { flex: none; }
  .part > section { display: flex; flex-direction: column; gap: 8px; }
  .part > section + section, .when { margin-top: 10px; }
  li { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 8px 12px; }
  li > .dot { margin-top: 6px; }
  .whole { display: inline-block; } /* a date is not torn apart */
  .what { flex: 1 1 260px; min-width: 0; overflow-wrap: anywhere; }
  .acts { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: 8px 12px; margin-left: auto; }
  .acked strong { font-weight: 400; }
  .failed { flex-basis: 100%; }
  .general { display: flex; flex-direction: column; gap: 14px; }
  .general :global(.field) { margin: 0; }
  .fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(200px, 100%), 1fr)); gap: 14px 16px; }
</style>
