<script lang="ts">
  import { t } from '../lib/i18n/index.svelte';
  import { ApiError, toApiError, status, setDeviceName, deviceAddresses, setDeviceAddresses, remoteShow, remoteSet, remoteClear, remoteInfo } from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import { UPDATE_API_LEVEL } from '../lib/stores/update.svelte';
  import type { AddressesView, HubInfoView, RemoteView } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  // The three sections load independently once; a failed load shows its error
  // above its form, the form stays mounted and its save button is disabled.
  let name = $state('');
  let nameLoaded = $state(false);
  let nameError = $state<ApiError | null>(null);
  let renamed = $state(false);
  let addrText = $state('');
  let addr = $state<AddressesView | null>(null);
  let addrError = $state<ApiError | null>(null);
  let addrSaved = $state(false);
  let remote = $state<RemoteView | null>(null);
  let target = $state('');
  let remoteError = $state<ApiError | null>(null);
  let confirmClear = $state(false);
  let busy = $state<string | null>(null);

  $effect(() => {
    let live = true;
    status().then((s) => { if (live) { name = s.device_name; nameLoaded = true; } }, (e) => { if (live) nameError = toApiError(e); });
    deviceAddresses().then((a) => { if (live) { addr = a; addrText = a.addresses.join('\n'); } }, (e) => { if (live) addrError = toApiError(e); });
    remoteShow().then((r) => { if (live) remote = r; }, (e) => { if (live) remoteError = toApiError(e); });
    return () => { live = false; };
  });

  // The hub's version comes over SSH and may take a while: it never holds up
  // or breaks the rest of the page.
  let hub = $state<HubInfoView | null>(null);
  let hubError = $state<ApiError | null>(null);
  const askHub = $derived(remote?.configured === true && (connection.apiLevel ?? 0) >= UPDATE_API_LEVEL ? remote.target : undefined);
  $effect(() => {
    hub = null;
    hubError = null;
    if (askHub === undefined) return;
    let live = true;
    remoteInfo().then((v) => { if (live) hub = v; }, (e) => { if (live) hubError = toApiError(e); });
    return () => { live = false; };
  });
  const hubOlder = $derived(hub?.older || hubError?.code === 'hub_unsupported');

  // run guards every action against a second start while one is running
  async function run(which: string, fn: () => Promise<void>, onErr: (e: ApiError) => void) {
    if (busy) return;
    busy = which;
    try {
      await fn();
    } catch (e) {
      onErr(toApiError(e));
    } finally {
      busy = null;
    }
  }

  const rename = () => run('name', async () => {
    renamed = false;
    await setDeviceName(name.trim());
    nameError = null;
    renamed = true;
  }, (e) => (nameError = e));

  const saveAddr = () => run('addr', async () => {
    addrSaved = false;
    addr = await setDeviceAddresses(addrText.split('\n').map((l) => l.trim()).filter(Boolean));
    addrText = addr.addresses.join('\n');
    addrError = null;
    addrSaved = true;
  }, (e) => (addrError = e));

  const setHub = () => run('hub', async () => {
    remote = await remoteSet(target.trim());
    remoteError = null;
  }, (e) => (remoteError = e));

  const clearHub = () => run('clear', async () => {
    await remoteClear();
    confirmClear = false;
    remote = { configured: false, key_file: remote?.key_file ?? '', device: remote?.device ?? '' };
    remoteError = null;
    try {
      remote = await remoteShow();
    } catch (e) {
      remoteError = toApiError(e);
    }
  }, (e) => { confirmClear = false; remoteError = e; });

  async function copy(text: string) {
    try {
      await ipc.writeClipboard(text);
      remoteError = null;
    } catch (e) {
      remoteError = toApiError(e);
    }
  }
</script>

<h1>{t('device.title')}</h1>

<section>
  <ErrorText error={nameError} />
  <Field id="dname" label={t('device.name')} bind:value={name} />
  {#if renamed}<p role="status">{t('device.renamed')}</p>{/if}
  <Button onclick={rename} busy={busy === 'name'} disabled={busy !== null || !nameLoaded || name.trim() === '' || !canAct()}>{t('device.saveName')}</Button>
</section>

<section>
  <ErrorText error={addrError} />
  <Field id="addrs" label={t('device.addresses')} bind:value={addrText} multiline mono hint={t('device.addressesHelp')} />
  {#if addr}
    <ul>
      {#each addr.pools as p (p.pool)}
        <li>{p.announced ? t('device.announced', { pool: p.pool }) : t('device.notAnnounced', { pool: p.pool })}</li>
      {/each}
    </ul>
  {/if}
  {#if addrSaved}<p role="status">{t('device.addressesSaved')}</p>{/if}
  <Button onclick={saveAddr} busy={busy === 'addr'} disabled={busy !== null || addr === null || !canAct()}>{t('device.saveAddresses')}</Button>
</section>

<section>
  <h2>{t('device.hub')}</h2>
  <ErrorText error={remoteError} />
  {#if remote === null && remoteError === null}
    <p class="help">{t('activity.loading')}</p>
  {:else if !remote?.configured}
    <Field id="hubtarget" label={t('device.hubTarget')} bind:value={target} />
    <Button onclick={setHub} busy={busy === 'hub'} disabled={busy !== null || target.trim() === '' || !canAct()}>{t('device.hubSet')}</Button>
  {:else}
    <p class="wrap">{t('device.hubTargetIs', { target: remote.target ?? '' })}</p>
    {#if askHub !== undefined}
      <p data-testid="hub-version">
        {#if hub}{t('device.hubVersion', { version: hub.version })}
        {:else if hubError?.code === 'hub_unsupported'}{t('device.hubVersionOld')}
        {:else if hubError?.code === 'hub_unreachable'}{t('device.hubVersionUnreachable')}
        {:else if hubError}{t('device.hubVersionError', { error: hubError.message })}
        {:else}{t('device.hubVersionAsking')}{/if}
      </p>
      {#if hubOlder}<p data-testid="hub-older">{t('device.hubOlder')} <code>scripts/hub/setup.sh</code></p>{/if}
    {/if}
    {#if remote.public_key}
      <p>{t('device.publicKey')}:</p>
      <pre class="wrap">{remote.public_key}</pre>
      <Button variant="secondary" onclick={() => copy(remote!.public_key!)}>{t('device.copyKey')}</Button>
    {/if}
    {#if remote.authorized_keys_line}
      <p>{t('device.authLine')}:</p>
      <pre class="wrap">{remote.authorized_keys_line}</pre>
      <Button variant="secondary" onclick={() => copy(remote!.authorized_keys_line!)}>{t('device.copyLine')}</Button>
      <p class="help">{t('device.authLineHelp')}</p>
    {/if}
    <Button variant="danger" onclick={() => (confirmClear = true)} disabled={busy !== null || !canAct()}>{t('device.hubClear')}</Button>
  {/if}
</section>

<ConfirmDialog open={confirmClear} title={t('device.hubClearTitle')} confirmLabel={t('device.hubClearConfirm')} danger
        busy={busy === 'clear'} onconfirm={clearHub} oncancel={() => (confirmClear = false)}>
  <p>{t('device.hubClearText')}</p>
</ConfirmDialog>

<style>
  .wrap { overflow-wrap: anywhere; white-space: pre-wrap; }
</style>
