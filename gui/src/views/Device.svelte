<!-- The section "This device": how the other devices see and reach it. -->
<script lang="ts">
  import { onDestroy, untrack } from 'svelte';
  import { ApiError, toApiError, setDeviceName, deviceAddresses, setDeviceAddresses } from '../lib/api';
  import { isRefusal } from '../lib/formErrors';
  import type { AddressesView } from '../lib/gen/model';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import { staleNote } from '../lib/stores/link.svelte';
  import { statusStore } from '../lib/stores/status.svelte';
  import { topicStore } from '../lib/stores/topics.svelte';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  const device = statusStore();
  const addresses = topicStore(['status', 'pools'], deviceAddresses, { retry: true });
  onDestroy(() => { device.dispose(); addresses.dispose(); });

  const up = $derived(connection.state === 'up');
  // only what has a value can be old
  const failed = $derived((!!device.value && !!device.error) || (!!addresses.value && !!addresses.error));
  const note = $derived(staleNote(!!device.value || !!addresses.value, failed));

  // The fields, and what they were filled with last: a field the user has not
  // touched follows the daemon, a half-typed one stays.
  let name = $state('');
  let nameFilled = '';
  let addrText = $state('');
  let addrFilled = '';
  /** The latest answer, also the one to a save. */
  let view = $state.raw<AddressesView | null>(null);
  $effect.pre(() => { if (addresses.value) view = addresses.value; });
  $effect(() => {
    const now = device.value?.device_name;
    if (now !== undefined) untrack(() => { if (name === nameFilled) name = nameFilled = now; });
  });
  $effect(() => {
    const now = view?.addresses.join('\n');
    if (now !== undefined) untrack(() => { if (addrText === addrFilled) addrText = addrFilled = now; });
  });

  // without an address there is nothing to announce, and yet a pool without one counts as announced:
  // that says only that it has the same as this device. One that has not still has older ones.
  const announces = $derived(!!view && (view.addresses.length > 0 || view.pools.some((p) => !p.announced)));

  type Action = 'name' | 'addresses';
  let busy = $state<Action | null>(null);
  // each field keeps its own answer until it is saved again
  let failure = $state<Partial<Record<Action, string>>>({});
  /** Not about what was typed, so it does not mark the field. */
  let refused = $state.raw<Partial<Record<Action, ApiError>>>({});
  let saved = $state<Partial<Record<Action, boolean>>>({});

  // one save at a time; its error shows at its field
  async function run(action: Action, fn: () => Promise<void>) {
    if (busy) return;
    busy = action;
    failure[action] = '';
    refused = { ...refused, [action]: undefined };
    saved[action] = false;
    try {
      await fn();
      saved[action] = true;
    } catch (e) {
      const err = toApiError(e);
      if (isRefusal(err)) refused = { ...refused, [action]: err };
      else failure[action] = err.message;
    } finally {
      busy = null;
    }
  }

  function rename() {
    const sent = name;
    return run('name', async () => {
      await setDeviceName(sent.trim());
      nameFilled = sent.trim();
      if (name === sent) name = nameFilled;
      void device.reload();
    });
  }

  function saveAddresses() {
    const sent = addrText;
    return run('addresses', async () => {
      const result = await setDeviceAddresses(sent.split('\n').map((l) => l.trim()).filter(Boolean));
      addrFilled = result.addresses.join('\n');
      if (addrText === sent) addrText = addrFilled;
      view = result;
      void addresses.reload(); // an older question must not bring the old ones back
    });
  }
</script>

{#snippet loadError(store: { error: ApiError | null; loading: boolean; reload: () => Promise<void> })}
  {#if store.error}
    <div class="row">
      <ErrorText error={store.error} />
      <Button variant="secondary" onclick={() => void store.reload()} busy={store.loading} disabled={!up}>{t('common.retry')}</Button>
    </div>
  {/if}
{/snippet}

<Panel title={t('device.title')} hint={t('settings.deviceHint')}>
  <div class="part">
    {#if note}<p class="muted">{t(note)}</p>{/if}
    {@render loadError(device)}
    <div class="part" oninput={() => (saved.name = false)}>
      <Field id="dname" label={t('device.name')} hint={t('settings.nameHint')} error={failure.name} bind:value={name}>
        <Button variant="secondary" onclick={rename} busy={busy === 'name'} disabled={busy !== null || !device.value || name.trim() === '' || !canAct()}>{t('device.saveName')}</Button>
      </Field>
    </div>
    <ErrorText error={refused.name ?? null} />
    {#if saved.name}<p role="status">{t('device.renamed')}</p>{/if}
  </div>
  <div class="part">
    {@render loadError(addresses)}
    <div class="part" oninput={() => (saved.addresses = false)}>
      <Field id="addrs" label={t('device.addresses')} hint={t('device.addressesHelp')} error={failure.addresses} bind:value={addrText} multiline mono />
    </div>
    {#if view && up && !addresses.error && announces && view.pools.length > 0}
      <ul class="muted">
        {#each view.pools as p (p.pool)}
          <li>{p.announced ? t('device.announced', { pool: p.pool }) : t('device.notAnnounced', { pool: p.pool })}</li>
        {/each}
      </ul>
    {/if}
    <div class="row">
      <Button variant="secondary" onclick={saveAddresses} busy={busy === 'addresses'} disabled={busy !== null || !view || !canAct()}>{t('device.saveAddresses')}</Button>
      {#if saved.addresses}<p role="status">{t('device.addressesSaved')}</p>{/if}
    </div>
    <ErrorText error={refused.addresses ?? null} />
  </div>
  {#if device.value}
    <dl class="part">
      <dt>{t('settings.deviceId')}</dt>
      <dd class="mono">{device.value.device_id}</dd>
    </dl>
  {/if}
</Panel>

<style>
  ul { margin: 0; padding-left: 1.2em; }
  dt { font-weight: 600; }
  dd { margin: 0; }
  .part > :global(.part) { align-self: stretch; }
</style>
