<script lang="ts">
  import * as api from '../lib/api';
  import { ipc } from '../lib/ipc';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { navigate } from '../lib/router.svelte';
  import { placeError, type FormErrors } from '../lib/formErrors';
  import { looksLikeCode, normalizeCode } from '../lib/inviteCode';
  import Field from '../lib/ui/Field.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { labelledby }: { labelledby?: string } = $props();

  let code = $state('');
  let folder = $state('');
  let name = $state('');
  let busy = $state(false);
  let errors = $state<FormErrors<'code' | 'folder' | 'name'>>({});

  async function choose() {
    const picked = await ipc.pickFolder();
    if (picked) folder = picked;
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    errors = {};
    const c = normalizeCode(code);
    if (!c) errors.code = t('field.required');
    else if (!looksLikeCode(c)) errors.code = t('join.codeFormat');
    if (errors.code) return;
    busy = true;
    try {
      const p = await api.joinPool({ code: c, path: folder.trim(), name: name.trim() });
      navigate(`/pool/${encodeURIComponent(p.id)}`);
    } catch (err) {
      errors = placeError(api.toApiError(err), {
        code: ['code', 'invite'],
        folder: ['path', 'folder', 'directory'],
        name: ['name', 'named'],
      });
    } finally {
      busy = false;
    }
  }
</script>

<form aria-labelledby={labelledby} onsubmit={submit} novalidate>
  <Field id="join-code" label={t('join.code')} bind:value={code} error={errors.code} multiline mono testid="join-code" />
  <Field id="join-folder" label={t('join.folder')} bind:value={folder} error={errors.folder} hint={t('join.folderHint')} mono testid="join-folder">
    <Button variant="secondary" onclick={choose} testid="join-choose">{t('common.choose')}</Button>
  </Field>
  <Field id="join-name" label={t('join.name')} bind:value={name} error={errors.name} testid="join-name" />
  <Button type="submit" {busy} disabled={!canAct()} testid="join-submit">{t('join.submit')}</Button>
  <ErrorText error={errors.form ?? null} reveal />
</form>
