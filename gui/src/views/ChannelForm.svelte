<script lang="ts">
  import { untrack } from 'svelte';
  import { t, type Key } from '../lib/i18n/index.svelte';
  import { ApiError, notifySet, notifyTest } from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { canAct } from '../lib/stores/connection.svelte';
  import { parseDuration } from '../lib/duration';
  import type { ChannelView, NotifySetRequest, ChannelTestResult } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { channel, stale = false, onchanged }: { channel: ChannelView; stale?: boolean; onchanged: () => void } = $props();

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
  let error = $state<ApiError | null>(null);
  let busy = $state<string | null>(null);
  let topic = $state('');
  let tests = $state<ChannelTestResult[]>([]);
  let saved = $state(false);

  async function send(what: string, req: NotifySetRequest): Promise<boolean> {
    if (busy || stale) return false;
    busy = what;
    saved = false;
    try {
      const res = await notifySet(req);
      if (res.topic) topic = res.topic;
      error = null;
      saved = what === 'save';
      if (what === 'save' && req.events) eventsFilled = key(req.events); // now clean
      onchanged();
      return true;
    } catch (e) {
      error = e as ApiError;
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
      } else {
        (req as Record<string, unknown>)[f] = v;
      }
    }
    fieldErrors = errs;
    if (Object.keys(errs).length > 0) return;
    if (name === 'mail' && tls !== '') req.tls = tls;
    if (name !== 'kuma' && key(events) !== eventsFilled) req.events = [...events];
    void send('save', req);
  }

  async function test() {
    if (busy || stale) return;
    busy = 'test';
    tests = [];
    try {
      tests = await notifyTest(name);
      error = null;
    } catch (e) {
      error = e as ApiError;
    } finally {
      busy = null;
    }
  }

  async function copy() {
    try {
      await ipc.writeClipboard(topic);
    } catch (e) {
      error = e as ApiError;
    }
  }
</script>

<section class="channel">
  <h3>{name}</h3>
  <label>
    <input type="checkbox" checked={channel.enabled} disabled={busy !== null || stale}
      onchange={(e) => void toggle(e.currentTarget as HTMLInputElement)} />
    {t('notify.channel.enabled', { channel: name })}
  </label>
  {#if channel.target}<p class="wrap">{channel.target}</p>{/if}
  {#if channel.problem}<p class="error wrap">{channel.problem}</p>{/if}
  {#if channel.last_error}<p class="error wrap">{channel.last_error}</p>{/if}

  {#each fields as f (f)}
    <Field id={`${name}-${f}`} label={t(`notify.field.${f}` as Key)} bind:value={values[f]}
      placeholder={f === 'interval_s' ? '10m' : ''} hint={t('notify.unchangedHint')} error={fieldErrors[f] ?? ''} />
  {/each}
  {#if name === 'mail'}
    <label>{t('notify.field.tls')}
      <select bind:value={tls}>
        <option value="">{t('notify.tlsUnchanged')}</option>
        <option value="starttls">STARTTLS</option>
        <option value="tls">TLS</option>
      </select>
    </label>
  {/if}
  {#if name !== 'kuma'}
    <fieldset>
      <legend>{t('notify.channel.events')}</legend>
      {#each EVENTS as ev (ev)}
        <label><input type="checkbox" bind:group={events} value={ev} /> {t(`notify.event.${ev}` as Key)}</label>
      {/each}
    </fieldset>
  {/if}
  {#if name === 'ntfy'}
    <Button variant="secondary" onclick={() => void send('topic', { channel: 'ntfy', generate_topic: true })}
      busy={busy === 'topic'} disabled={busy !== null || stale || !canAct()}>{t('notify.generateTopic')}</Button>
    {#if topic}
      <p class="wrap">{t('notify.topicOnce')} <code>{topic}</code></p>
      <Button variant="secondary" onclick={() => void copy()}>{t('notify.copy')}</Button>
    {/if}
  {/if}

  <ErrorText {error} />
  {#if saved}<p role="status">{t('notify.saved')}</p>{/if}
  <Button testid={`channel-save-${name}`} onclick={save} busy={busy === 'save'} disabled={busy !== null || stale || !canAct()}>{t('notify.saveChannel')}</Button>
  <Button variant="secondary" onclick={() => void test()} busy={busy === 'test'} disabled={busy !== null || stale || !canAct()}>{t('notify.test')}</Button>
  {#each tests as r, i (r.channel + i)}
    {#if r.ok}
      <p>{t('notify.testOk', { channel: r.channel })}</p>
    {:else}
      <p class="error wrap"><strong>{r.channel}</strong> <span>{r.error || t('notify.testFailed')}</span></p>
    {/if}
  {/each}
</section>

<style>
  .wrap { overflow-wrap: anywhere; }
</style>
