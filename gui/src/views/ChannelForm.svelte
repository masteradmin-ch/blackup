<!-- One way to send messages: its state, and on demand its settings. -->
<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { targetText } from '../lib/alarmText';
  import { copySecret, CLEAR_AFTER_MS } from '../lib/clipboard';
  import { formatDate, hasKey, t, type Key } from '../lib/i18n/index.svelte';
  import { ApiError, notifySet, notifyTest, toApiError } from '../lib/api';
  import { canAct } from '../lib/stores/connection.svelte';
  import { parseDuration } from '../lib/duration';
  import type { ChannelView, NotifySetRequest, ChannelTestResult } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { channel, targetCode, stale = false, onchanged }: {
    channel: ChannelView;
    /** Why it has no target yet, if the daemon says so. */
    targetCode?: string;
    /** What is known of it is not current: nothing can be changed. */
    stale?: boolean;
    onchanged: () => void;
  } = $props();

  // Only paths of 0600 files are typed here; secrets themselves never are.
  const FIELDS: Record<string, string[]> = {
    ntfy: ['url', 'topic_file', 'token_file'],
    mail: ['host', 'port', 'user', 'password_file', 'from', 'to'],
    kuma: ['push_url_file', 'interval_s'],
  };
  const EVENTS = ['alarm', 'recovery', 'hint'];
  // a channel form is keyed by name, so the name never changes
  // svelte-ignore state_referenced_locally
  const name = channel.name;
  const fields = FIELDS[name] ?? [];
  const uid = $props.id();
  const nameOf = (channelName: string) => {
    const k = `notify.channel.${channelName}.name`;
    return hasKey(k) ? t(k) : channelName;
  };
  const sendLabel = $derived.by(() => {
    const k = `notify.channel.${name}.send`;
    return hasKey(k) ? t(k) : t('notify.channel.enabled', { channel: name });
  });
  const label = $derived(nameOf(name));

  // empty = unchanged, for every field of every channel (the daemon never shows the current values)
  let values = $state<Record<string, string>>(Object.fromEntries(fields.map((f) => [f, ''])));
  let tls = $state(''); // '' = unchanged
  // svelte-ignore state_referenced_locally
  let events = $state<string[]>([...channel.events]);
  const key = (e: string[]) => [...e].sort().join(',');
  // svelte-ignore state_referenced_locally
  let eventsFilled = $state(key(channel.events)); // what the checkboxes were last filled from
  $effect(() => {
    const fresh = [...channel.events];
    untrack(() => {
      if (key(events) === eventsFilled) events = fresh; // not edited: follow the reload
      eventsFilled = key(fresh);
    });
  });
  let fieldErrors = $state<Record<string, string>>({});
  /** One at a time, shown at what failed. */
  let failed = $state.raw<{ at: 'enable' | 'topic' | 'save'; error: ApiError } | null>(null);
  let busy = $state<string | null>(null);
  let topic = $state('');
  let tests = $state<ChannelTestResult[]>([]);
  let saved = $state(false);
  let open = $state(false);

  const dirty = $derived(fields.some((f) => values[f]?.trim()) || tls !== '' || key(events) !== eventsFilled);
  // the daemon keeps the last error after a success
  const failing = $derived(!!channel.last_error && !(channel.last_ok && channel.last_error_at && Date.parse(channel.last_ok) > Date.parse(channel.last_error_at)));
  const broken = $derived(channel.enabled && !stale && (!!channel.problem || failing));
  const stateText = $derived(stale ? t('board.unknown') : !channel.enabled ? t('notify.channel.off') : broken ? t('notify.channel.failing') : t('notify.channel.on'));
  const lastError = $derived.by(() => {
    if (!channel.last_error) return '';
    if (!channel.last_error_at) return channel.last_error;
    return t('notify.channel.lastError', { when: formatDate(channel.last_error_at), error: channel.last_error });
  });

  async function send(what: 'enable' | 'topic' | 'save', req: NotifySetRequest): Promise<boolean> {
    if (busy || stale) return false;
    busy = what;
    saved = false;
    try {
      const res = await notifySet(req);
      if (res.topic) {
        topic = res.topic;
        copied = false;
      }
      failed = null;
      saved = what === 'save';
      if (what === 'save' && req.events) eventsFilled = key(req.events); // now clean
      onchanged();
      return true;
    } catch (e) {
      failed = { at: what, error: toApiError(e) };
      return false;
    } finally {
      busy = null;
    }
  }

  async function toggle(box: HTMLInputElement) {
    const wanted = box.checked;
    if (!(await send('enable', { channel: name, enabled: wanted }))) box.checked = channel.enabled;
  }

  function save() {
    const req: NotifySetRequest = { channel: name };
    const errs: Record<string, string> = {};
    for (const f of fields) {
      const v = (values[f] ?? '').trim();
      if (v === '') continue;
      if (f === 'port') {
        if (!/^\d+$/.test(v)) errs[f] = t('form.wholeNumber');
        else req.port = Number(v);
      } else if (f === 'interval_s') {
        const n = parseDuration(v);
        if (n === null) errs[f] = t('backup.badDuration');
        else req.interval_s = n;
      } else if (f === 'to') {
        req.to = v.split(',').map((s) => s.trim()).filter(Boolean);
      } else if (f.endsWith('_file') && !v.startsWith('/')) {
        // the daemon's error would repeat it, and it may be the secret itself
        errs[f] = t('notify.badPath');
      } else {
        (req as Record<string, unknown>)[f] = v;
      }
    }
    fieldErrors = errs;
    if (Object.keys(errs).length > 0) return;
    if (name === 'mail' && tls !== '') req.tls = tls;
    if (name !== 'kuma' && key(events) !== eventsFilled) req.events = [...events];
    const sent = { ...values };
    const sentTls = tls;
    void send('save', req).then((ok) => {
      if (!ok) return;
      // empty again, that is "unchanged"; what was typed meanwhile stays
      for (const f of fields) if (values[f] === sent[f]) values[f] = '';
      if (tls === sentTls) tls = '';
    });
  }

  async function test() {
    if (busy || stale) return;
    busy = 'test';
    tests = [];
    try {
      tests = await notifyTest(name);
      failed = null;
    } catch (e) {
      failed = { at: 'save', error: toApiError(e) };
    } finally {
      busy = null;
    }
  }

  // Who knows the topic can read the messages, so it is copied like an invite code.
  let copied = $state(false);
  let hintTimer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => clearTimeout(hintTimer));
  async function copy() {
    clearTimeout(hintTimer);
    copied = false;
    try {
      await copySecret(topic);
    } catch (e) {
      failed = { at: 'topic', error: toApiError(e) };
      return;
    }
    copied = true;
    hintTimer = setTimeout(() => (copied = false), CLEAR_AFTER_MS);
  }

  function toggleForm() {
    open = !open;
    if (!open) topic = ''; // it is shown only once
  }
</script>

{#snippet errorAt(at: 'enable' | 'topic' | 'save')}
  {#if failed?.at === at}<ErrorText error={failed.error} />{/if}
{/snippet}

<section aria-labelledby="{uid}-name">
  <div class="row">
    <div class="what">
      <div class="name"><h2 id="{uid}-name">{label}</h2> <p class={broken ? 'problem' : 'muted'}>{stateText}</p></div>
      {#if channel.target}<p class="muted"><bdi>{targetText(channel.target, targetCode)}</bdi></p>{/if}
      {#if channel.problem}<p class:problem={broken}><bdi>{channel.problem}</bdi></p>{/if}
      {#if lastError}<p class={broken && failing ? 'problem' : 'muted'}><bdi>{lastError}</bdi></p>{/if}
      {#if dirty && !open}<p>{t('notify.channel.unsaved')}</p>{/if}
    </div>
    <Button variant="secondary" onclick={toggleForm} label={`${t('notify.channel.change')}: ${label}`}
      expanded={open} controls="{uid}-form" testid={`channel-change-${name}`}>{t('notify.channel.change')}</Button>
  </div>

  <div id="{uid}-form" class="form" hidden={!open} oninput={() => (saved = false)}>
    <div>
      <label class="check">
        <input type="checkbox" checked={channel.enabled} disabled={busy !== null || stale} aria-describedby="{uid}-enabled"
          onchange={(e) => void toggle(e.currentTarget as HTMLInputElement)} />
        {sendLabel}
      </label>
      <p class="muted" id="{uid}-enabled">{t('notify.channel.enabledHint')}</p>
      {@render errorAt('enable')}
    </div>
    {#if fields.length > 0}<p class="muted">{t('notify.channel.formHint')}</p>{/if}

    <div class="fields">
      {#each fields as f (f)}
        <Field id={`${name}-${f}`} label={t(`notify.field.${f}` as Key)} bind:value={values[f]}
          placeholder={f === 'interval_s' ? '10m' : ''} error={fieldErrors[f] ?? ''} />
      {/each}
      {#if name === 'mail'}
        <div class="field">
          <label for="mail-tls">{t('notify.field.tls')}</label>
          <select id="mail-tls" bind:value={tls}>
            <option value="">{t('notify.tlsUnchanged')}</option>
            <option value="starttls">STARTTLS</option>
            <option value="tls">TLS</option>
          </select>
        </div>
      {/if}
    </div>
    {#if name !== 'kuma'}
      <fieldset>
        <legend>{t('notify.channel.events')}</legend>
        {#each EVENTS as ev (ev)}
          <label class="check"><input type="checkbox" bind:group={events} value={ev} /> {t(`notify.event.${ev}` as Key)}</label>
        {/each}
      </fieldset>
    {/if}
    {#if name === 'ntfy'}
      <div>
        <Button variant="secondary" onclick={() => void send('topic', { channel: 'ntfy', generate_topic: true })}
          busy={busy === 'topic'} disabled={busy !== null || stale || !canAct()}>{t('notify.generateTopic')}</Button>
        {#if topic}
          <div class="row topic">
            <p>{t('notify.topicOnce')} <code>{topic}</code></p>
            <Button variant="secondary" onclick={() => void copy()}>{t('notify.copy')}</Button>
            {#if copied}<p role="status">{t('invite.copied')}</p>{/if}
          </div>
        {/if}
        {@render errorAt('topic')}
      </div>
    {/if}

    <div>
      <div class="bar">
        <Button testid={`channel-save-${name}`} onclick={save} busy={busy === 'save'} disabled={busy !== null || stale || !canAct()}>{t('notify.saveChannel')}</Button>
        <Button variant="secondary" onclick={() => void test()} busy={busy === 'test'} disabled={busy !== null || stale || !canAct()}>{t('notify.test')}</Button>
        {#if saved}<p role="status">{t('notify.saved')}</p>{/if}
      </div>
      {@render errorAt('save')}
      <!-- always there, so that what appears in it is read out -->
      <div role="status">
        {#each tests as r, i (r.channel + i)}
          {#if r.ok}
            <p>{t('notify.testOk', { channel: nameOf(r.channel) })}</p>
          {:else}
            <p class="problem"><strong>{nameOf(r.channel)}</strong> <span>{r.error || t('notify.testFailed')}</span></p>
          {/if}
        {/each}
      </div>
    </div>
  </div>
</section>

<style>
  h2, p, .form :global(.field) { margin: 0; }
  h2 { font-size: 15px; }
  .row, .bar { display: flex; align-items: center; gap: 8px 16px; }
  .bar, .name { flex-wrap: wrap; }
  .name { display: flex; align-items: baseline; gap: 0 12px; }
  .what { flex: 1; min-width: 0; }
  .topic { margin-top: 8px; }
  .topic p { min-width: 0; }
  /* what came of it, below the buttons */
  .form div > :global(.error-text), div[role='status'] > p { margin-top: 8px; }
  section { overflow-wrap: anywhere; }
  .muted { color: var(--mut); }
  .problem { color: var(--warn); }
  .form { display: flex; flex-direction: column; gap: 14px; margin-top: 14px; padding-top: 14px; border-top: 1px solid var(--line); }
  .form[hidden] { display: none; }
  .fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr)); gap: 14px 16px; }
  .check { display: flex; align-items: center; gap: 8px; min-height: 32px; }
  fieldset { display: flex; flex-wrap: wrap; gap: 0 20px; margin: 0; padding: 0; border: 0; min-width: 0; }
  legend { padding: 0; font-weight: 600; }
  .bar p { min-width: 0; }
</style>
