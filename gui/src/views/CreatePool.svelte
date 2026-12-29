<script lang="ts">
  import * as api from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { navigate } from '../lib/router.svelte';
  import { placeError, type FormErrors } from '../lib/formErrors';
  import Field from '../lib/ui/Field.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { labelledby }: { labelledby?: string } = $props();

  let name = $state('');
  let folder = $state('');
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
      const r = await api.createPool({ name: name.trim(), path: folder.trim() });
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
  <Button type="submit" {busy} disabled={!canAct()} testid="create-submit">{t('create.submit')}</Button>
  <ErrorText error={errors.form ?? null} reveal />
</form>
