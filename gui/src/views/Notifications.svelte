<script lang="ts">
  import { untrack } from 'svelte';
  import { t, formatDate, type Key } from '../lib/i18n/index.svelte';
  import { ApiError, notifyStatus, notifyHistory, notifyAck, notifySet, toApiError } from '../lib/api';
  import { parseDuration, durationInput } from '../lib/duration';
  import { topicStore, sharedTopicStore, type TopicStore } from '../lib/stores/topics.svelte';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import type { AlarmView } from '../lib/gen/model';
  import { alarmText } from '../lib/poolText';
  import Button from '../lib/ui/Button.svelte';
  import Banner from '../lib/ui/Banner.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';
  import ChannelForm from './ChannelForm.svelte';

  type Tab = 'active' | 'history' | 'channels';
  const tabs: Tab[] = ['active', 'history', 'channels'];
  let tab = $state<Tab>('active');

  // reloads on the `alarms` topic; the desktop glue's 5-min tick reloads that topic for the hub's alarms
  const st = sharedTopicStore('alarms', notifyStatus);
  // joining the store the desktop glue already holds: fetch fresh (hub) alarms now, not at the next tick
  if (!st.loading && connection.state === 'up') void st.reload();
  let hist = $state<TopicStore<AlarmView[]> | null>(null); // created when the history tab opens
  $effect(() => () => {
    st.dispose();
    hist?.dispose();
  });
  $effect(() => {
    if (tab === 'history' && !untrack(() => hist)) hist = topicStore('alarms', () => notifyHistory());
  });

  let actionError = $state<ApiError | null>(null);
  let busy = $state(false);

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
  // The last good status stays so the channel forms keep their input; the alarm lists are hidden under an error.
  const lastGood = $derived(st.value);
  const status = $derived(st.error ? null : st.value);
  const active = $derived(status ? status.alarms.filter((a) => !a.resolved).sort(newestFirst) : []);
  const history = $derived(hist && !hist.error && hist.value ? [...hist.value].sort(newestFirst) : null);

  async function ack(req: { id?: string; all?: boolean }) {
    if (busy) return;
    busy = true;
    try {
      await notifyAck(req);
      actionError = null;
      await st.reload();
      await hist?.reload();
    } catch (e) {
      actionError = toApiError(e);
    } finally {
      busy = false;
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
    try {
      await notifySet({ alarm_after_s: after, disk_min_free_pct: disk, remind_s: remind });
      actionError = null;
      generalSaved = true;
      generalFilled = { ...general }; // clean now: the reload below brings the canonical text
      await st.reload();
    } catch (e) {
      actionError = toApiError(e);
    } finally {
      busy = false;
    }
  }
</script>

<h1>{t('notify.title')}</h1>
<div role="tablist">
  {#each tabs as k (k)}
    <button role="tab" aria-selected={tab === k} onclick={() => (tab = k)}>{t(`notify.tab.${k}` as Key)}</button>
  {/each}
</div>
<ErrorText error={st.error} />
<ErrorText error={actionError} />
{#if status?.config_error}<Banner kind="error"><span class="wrap">{status.config_error}</span></Banner>{/if}
{#if status?.hub_error}<Banner kind="info"><span class="wrap">{t('notify.hubError', { error: status.hub_error })}</span></Banner>{/if}

{#if tab === 'active' && status}
  {#if active.length === 0}
    <p>{t('notify.noAlarms')}</p>
  {:else}
    {#if active.some((a) => !a.acked)}
      <Button onclick={() => void ack({ all: true })} busy={busy} disabled={busy || !canAct()}>{t('notify.ackAll')}</Button>
    {/if}
    <ul>
      {#each active as a (a.id)}
        <li class:acked={!!a.acked}>
          <strong class="wrap">{a.title}</strong>
          {#if a.on_hub}<span class="tag">{t('backup.onHubTag')}</span>{/if}
          <span>{t('notify.raised', { when: formatDate(a.raised) })}</span>
          <p class="wrap">{alarmText(a)}</p>
          {#if a.acked}
            <em>{t('notify.acked')}</em>
          {:else}
            <Button variant="secondary" onclick={() => void ack({ id: a.id })} disabled={busy || !canAct()}>{t('notify.ack')}</Button>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
{:else if tab === 'history'}
  <ErrorText error={hist?.error ?? null} />
  {#if history}
    <ul>
      {#each history as a (a.id + a.raised)}
        <li class:resolved={!!a.resolved}>
          <strong class="wrap">{a.title}</strong>
          {#if a.on_hub}<span class="tag">{t('backup.onHubTag')}</span>{/if}
          · {formatDate(a.raised)}
          {#if a.resolved}· {t('notify.resolved', { when: formatDate(a.resolved) })}{/if}
        </li>
      {/each}
    </ul>
  {/if}
{/if}
{#if lastGood}
<div hidden={tab !== 'channels'}>
  {#each lastGood.channels as c (c.name)}<ChannelForm channel={c} stale={!!st.error} onchanged={() => void st.reload()} />{/each}
  <section>
    <h3>{t('notify.general')}</h3>
    <Field id="alarm_after_s" label={t('notify.field.alarm_after_s')} bind:value={general.alarm_after_s} error={generalErrors.alarm_after_s ?? ''} />
    <Field id="disk_min_free_pct" label={t('notify.field.disk_min_free_pct')} bind:value={general.disk_min_free_pct} error={generalErrors.disk_min_free_pct ?? ''} />
    <Field id="remind_s" label={t('notify.field.remind_s')} bind:value={general.remind_s} error={generalErrors.remind_s ?? ''} />
    {#if generalSaved}<p role="status">{t('notify.saved')}</p>{/if}
    <Button testid="general-save" onclick={() => void saveGeneral()} busy={busy} disabled={busy || !!st.error || !canAct()}>{t('notify.saveChannel')}</Button>
  </section>
</div>
{/if}

<style>
  .wrap { overflow-wrap: anywhere; }
  .resolved, .acked { opacity: 0.6; }
  .tag { border: 1px solid var(--line); border-radius: 4px; padding: 0 0.3em; font-size: 0.8em; }
</style>
