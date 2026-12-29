<!-- This device's access to the hub: set it up, what the hub has to know, its version, remove it. -->
<script lang="ts">
  import { tick } from 'svelte';
  import { type ApiError, remoteClear, remoteSet, toApiError } from '../../lib/api';
  import type { HubInfoView, RemoteView } from '../../lib/gen/model';
  import { t } from '../../lib/i18n/index.svelte';
  import { ipc } from '../../lib/ipc';
  import { knowHub } from '../../lib/needs.svelte';
  import { canAct } from '../../lib/stores/connection.svelte';
  import { reloadTopics } from '../../lib/stores/topics.svelte';
  import Button from '../../lib/ui/Button.svelte';
  import ConfirmDialog from '../../lib/ui/ConfirmDialog.svelte';
  import Field from '../../lib/ui/Field.svelte';
  import Icon from '../../lib/ui/Icon.svelte';
  import Panel from '../../lib/ui/Panel.svelte';
  import ErrorText from './ErrorText.svelte';

  /** remote null: not known. version null: this blackup cannot ask for it. works: the hub lets this device in. stale: only the last known state. */
  let { remote, version, works, stale, onchanged }: {
    remote: RemoteView | null;
    version: { value: HubInfoView | null; error: ApiError | null } | null;
    works: boolean;
    stale: boolean;
    onchanged: (r: RemoteView) => void;
  } = $props();

  type Action = 'set' | 'key' | 'line' | 'clear';
  let target = $state('');
  let confirmClear = $state(false);
  let busy = $state<Action | null>(null);
  let failed = $state.raw<{ action: Action; error: ApiError } | null>(null);
  let copied = $state<Action | null>(null);

  // The key is the next step until the hub lets this device in, and in the way afterwards.
  // What the user chose stays, for this hub.
  const uid = $props.id();
  const keyId = `${uid}-key`;
  let choice = $state.raw<{ target?: string; open: boolean } | null>(null);
  const keyOpen = $derived(choice && choice.target === remote?.target ? choice.open : !works);
  const choose = (open: boolean) => { choice = { target: remote?.target, open }; };

  let root = $state<HTMLElement | null>(null);
  /** What had the focus is gone: go on from here, unless the user is somewhere else by now. */
  async function focusOn(selector: string) {
    await tick();
    const at = document.activeElement;
    if (at && at !== document.body) return;
    const el = root?.querySelector<HTMLElement>(selector);
    if (el?.tagName === 'H2') el.tabIndex = -1;
    el?.focus();
  }
  const older = $derived(version?.error ? version.error.code === 'hub_unsupported' : version?.value?.older);

  // one action at a time; its error shows at its button
  async function run(action: Action, fn: () => Promise<void>) {
    if (busy) return;
    busy = action;
    failed = null;
    copied = null;
    try {
      await fn();
    } catch (e) {
      failed = { action, error: toApiError(e) };
    } finally {
      busy = null;
    }
  }

  function changed(r: RemoteView) {
    onchanged(r);
    knowHub(r.target ?? '');
    void reloadTopics(['alarms']);
  }

  async function set() {
    await run('set', async () => {
      changed(await remoteSet(target.trim()));
      choice = null;
      target = '';
    });
    if (!failed) await focusOn('h2');
  }

  async function clear() {
    await run('clear', async () => {
      await remoteClear();
      changed({ configured: false, key_file: remote?.key_file ?? '', device: remote?.device ?? '' });
    });
    confirmClear = false;
    if (!failed) await focusOn('#hubtarget');
  }

  const copy = (action: Action, text: string) => run(action, async () => {
    await ipc.writeClipboard(text);
    copied = action;
    choose(true); // it does not fold while the user is at it
  });
</script>

{#snippet error(action: Action)}
  {#if failed?.action === action}<ErrorText error={failed.error} reveal />{/if}
{/snippet}

{#snippet toCopy(action: Action, title: string, text: string, button: string, help: string)}
  <div class="part">
    <h3>{title}</h3>
    <pre class="mono">{text}</pre>
    <div class="row">
      <Button variant="secondary" onclick={() => copy(action, text)}>{button}</Button>
      {#if copied === action}<p role="status">{t('hub.copied')}</p>{/if}
    </div>
    {#if help}<p class="muted">{help}</p>{/if}
    {@render error(action)}
  </div>
{/snippet}

<div class="access" bind:this={root}>
  <Panel title={t('device.hub')} hint={remote?.configured === false ? t('hub.what') : undefined}>
    {#if !remote?.configured}
      <form class="part" onsubmit={(e) => { e.preventDefault(); void set(); }} novalidate>
        <Field id="hubtarget" label={t('device.hubTarget')} bind:value={target} />
        <div class="row"><Button type="submit" busy={busy === 'set'} disabled={busy !== null || target.trim() === '' || !canAct()}>{t('device.hubSet')}</Button></div>
        {@render error('set')}
      </form>
    {:else}
      <div class="hub">
        <Icon name="server" size={28} />
        <div class="part">
          <strong>{t('device.hubTargetIs', { target: remote.target ?? '' })}</strong>
          {#if version}
            <p class="muted" data-testid="hub-version">
              {#if stale}{version.value && !version.error ? t('backup.lastKnown', { state: t('device.hubVersion', { version: version.value.version }) }) : t('hub.notKnown')}
              {:else if version.error?.code === 'hub_unsupported'}{t('device.hubVersionOld')}
              {:else if version.error?.code === 'hub_unreachable'}{t('device.hubVersionUnreachable')}
              {:else if version.error}{t('device.hubVersionError', { error: version.error.message })}
              {:else if version.value}{t('device.hubVersion', { version: version.value.version })}
              {:else}{t('device.hubVersionAsking')}{/if}
            </p>
            {#if older && !stale}<p data-testid="hub-older">{t('device.hubOlder')} <code>scripts/hub/setup.sh</code></p>{/if}
          {/if}
        </div>
      </div>
      {#if remote.public_key || remote.authorized_keys_line}
        <div class="part">
          <div class="row">
            <button type="button" class="btn" aria-expanded={keyOpen} aria-controls={keyId} onclick={() => choose(!keyOpen)}>{t(keyOpen ? 'hub.hideKey' : 'hub.showKey')}</button>
          </div>
          <div id={keyId} class="key" hidden={!keyOpen}>
            {#if !works}<p>{t('hub.keyNext')}</p>{/if}
            {#if remote.authorized_keys_line}{@render toCopy('line', t('device.authLine'), remote.authorized_keys_line, t('device.copyLine'), t('device.authLineHelp'))}{/if}
            {#if remote.public_key}{@render toCopy('key', t('device.publicKey'), remote.public_key, t('device.copyKey'), '')}{/if}
          </div>
        </div>
      {/if}
      <div class="part">
        <div class="row">
          <div class="text"><h3>{t('device.hubClear')}</h3><p class="muted">{t('hub.clearHelp')}</p></div>
          <Button variant="danger" onclick={() => (confirmClear = true)} disabled={busy !== null || !canAct()}>{t('device.hubClear')}</Button>
        </div>
        {@render error('clear')}
      </div>
    {/if}
  </Panel>
</div>

<ConfirmDialog open={confirmClear} title={t('device.hubClearTitle')} confirmLabel={t('device.hubClearConfirm')} danger
               busy={busy === 'clear'} onconfirm={clear} oncancel={() => (confirmClear = false)}>
  <p>{t('device.hubClearText')}</p>
</ConfirmDialog>

<style>
  .part { display: flex; flex-direction: column; gap: 8px; min-width: 0; overflow-wrap: anywhere; }
  .key { display: flex; flex-direction: column; gap: 18px; margin-top: 6px; }
  .key[hidden] { display: none; }
  .hub { display: flex; gap: 16px; }
  .row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .text { flex: 1 1 260px; min-width: 0; }
  h3, p { margin: 0; }
  h3 { font-size: 15px; }
  pre { margin: 0; white-space: pre-wrap; font-size: 13px; }
  .muted { color: var(--mut); }
  .access :global(.field), .access :global(.error-text) { margin: 0; }
  .access :global(.error-text) { color: var(--warn); overflow-wrap: anywhere; }
</style>
