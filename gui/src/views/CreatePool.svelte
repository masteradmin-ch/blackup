<script lang="ts">
  import * as api from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct, connection } from '../lib/stores/connection.svelte';
  import { navigate } from '../lib/router.svelte';
  import { placeError, type FormErrors } from '../lib/formErrors';
  import Field from '../lib/ui/Field.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { labelledby }: { labelledby?: string } = $props();

  /** From this API level on blackup knows the field "software"; an older one refuses the request because of it. */
  const SOFTWARE_LEVEL = 7;
  const uid = $props.id();

  let name = $state('');
  let folder = $state('');
  let software = $state(false);
  const asksSoftware = $derived((connection.apiLevel ?? 0) >= SOFTWARE_LEVEL);
  let busy = $state(false);
  let errors = $state<FormErrors<'name' | 'folder'>>({});

  async function choose() {
    const picked = await ipc.pickFolder();
    if (picked) folder = picked;
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    errors = {};
    if (!name.trim()) errors.name = t('field.required');
    if (!folder.trim()) errors.folder = t('field.required');
    if (errors.name || errors.folder) return;
    busy = true;
    try {
      const r = await api.createPool({ name: name.trim(), path: folder.trim(), ...(asksSoftware && software && { software }) });
      navigate(`/pool/${encodeURIComponent(r.pool.id)}/invite`);
    } catch (err) {
      errors = placeError(api.toApiError(err), { name: ['name', 'named'], folder: ['path', 'folder', 'directory'] });
    } finally {
      busy = false;
    }
  }
</script>

<form aria-labelledby={labelledby} onsubmit={submit} novalidate>
  <Field id="create-name" label={t('create.name')} bind:value={name} error={errors.name} testid="create-name" />
  <Field id="create-folder" label={t('create.folder')} bind:value={folder} error={errors.folder} hint={t('create.hint')} mono testid="create-folder">
    <Button variant="secondary" onclick={choose} testid="create-choose">{t('common.choose')}</Button>
  </Field>
  {#if asksSoftware}
    <div class="software">
      <label><input type="checkbox" bind:checked={software} aria-describedby="{uid}-software" data-testid="create-software" /> {t('create.software')}</label>
      <p id="{uid}-software">{t('create.softwareHint')}</p>
    </div>
  {/if}
  <Button type="submit" {busy} disabled={!canAct()} testid="create-submit">{t('create.submit')}</Button>
  <ErrorText error={errors.form ?? null} reveal />
</form>

<style>
  .software { margin-bottom: 14px; }
  label { display: flex; align-items: center; gap: 10px; min-height: 44px; }
  input { flex: none; }
  p { margin: 0; color: var(--mut); font-size: 13px; }
</style>
