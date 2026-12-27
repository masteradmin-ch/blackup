<script lang="ts">
  import { t } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { ApiError, showPool, ignores, setIgnores, setPoolSettings, openPool, closePool, leavePool, removeMember } from '../lib/api';
  import type { PoolDetail, MemberView } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { id }: { id: string } = $props();

  const DAY = 86400;
  let pool = $state<PoolDetail | null>(null);
  let loadError = $state<ApiError | null>(null);
  let patternsText = $state('');
  let ignoreError = $state<ApiError | null>(null);
  let ignoreSaved = $state(false);
  let keepDays = $state('');
  let keepError = $state<ApiError | null>(null);
  let keepSaved = $state(false);
  let actionError = $state<ApiError | null>(null);
  let leaveNote = $state('');
  let left = $state(false);
  let busy = $state<string | null>(null); // which action is running
  let confirmLeave = $state(false);
  let removeTarget = $state<MemberView | null>(null);

  const others = $derived(pool ? pool.member_list.filter((m) => !m.self) : []);

  let keepInitial = '';

  // initial: fill the form fields (first load / id change); reloads after a
  // mutation refresh only `pool` so unsaved edits survive
  async function load(initial = false) {
    try {
      const p = await showPool(id);
      const pats = initial ? await ignores(id) : null;
      pool = p;
      if (pats) {
        patternsText = pats.join('\n');
        keepInitial = keepDays = String(Math.round(p.keep_versions_s / DAY));
      }
      loadError = null;
    } catch (e) {
      loadError = e as ApiError;
    }
  }
  $effect(() => { void id; load(true); });

  // run guards every action against a second start while one is running
  async function run(name: string, fn: () => Promise<void>, onError: (e: ApiError) => void) {
    if (busy) return;
    busy = name;
    try {
      await fn();
    } catch (e) {
      onError(e as ApiError); // shown by the caller's ErrorText, never swallowed
    } finally {
      busy = null;
    }
  }

  function saveIgnores() {
    ignoreSaved = false;
    const list = patternsText.split('\n').map((l) => l.trim()).filter((l) => l !== '');
    return run('ignores', async () => {
      patternsText = (await setIgnores(id, list)).join('\n');
      ignoreError = null;
      ignoreSaved = true;
    }, (e) => (ignoreError = e));
  }

  function saveKeep() {
    keepSaved = false;
    // untouched field: keep the stored value (it may not be a whole number of days)
    if (keepDays === keepInitial) return;
    const days = Number(keepDays);
    if (keepDays == null || String(keepDays).trim() === '' || !Number.isInteger(days) || days < 0) {
      keepError = new ApiError('usage', t('form.wholeNumber'));
      return;
    }
    return run('keep', async () => {
      const s = await setPoolSettings(id, { keep_versions_s: days * DAY });
      keepInitial = keepDays = String(Math.round(s.keep_versions_s / DAY));
      keepError = null;
      keepSaved = true;
    }, (e) => (keepError = e));
  }

  function toggleOpen() {
    return run('open', async () => {
      await (pool?.open ? closePool(id) : openPool(id));
      await load();
      actionError = null;
    }, (e) => (actionError = e));
  }

  function leave() {
    return run('leave', async () => {
      const res = await leavePool(id);
      confirmLeave = false;
      leaveNote = res.note ?? '';
      left = true;
      actionError = null;
    }, (e) => { confirmLeave = false; actionError = e; });
  }

  function remove() {
    const target = removeTarget;
    if (!target) return;
    return run('remove', async () => {
      await removeMember(id, target.device);
      removeTarget = null;
      await load();
      actionError = null;
    }, (e) => { removeTarget = null; actionError = e; });
  }
</script>

{#if loadError}
  <ErrorText error={loadError} />
{:else if !pool}
  <p>{t('poolsettings.loading')}</p>
{:else}
  <h1>{t('poolsettings.title', { pool: pool.name })}</h1>
  <ErrorText error={actionError} />

  {#if left}
    <p>{t('poolsettings.left')}</p>
    {#if leaveNote}<p>{leaveNote}</p>{/if}
  {:else}
    <section>
      <label for="ignores">{t('ignores.label')}</label>
      <textarea id="ignores" rows="8" bind:value={patternsText}></textarea>
      <p class="help">{t('ignores.help')}</p>
      <ErrorText error={ignoreError} />
      {#if ignoreSaved}<p role="status">{t('ignores.saved')}</p>{/if}
      <Button onclick={saveIgnores} busy={busy === 'ignores'} disabled={busy !== null || !canAct()}>{t('ignores.save')}</Button>
    </section>

    <section>
      <Field id="keep" label={t('poolsettings.keepVersionsDays')} type="number" bind:value={keepDays} />
      <ErrorText error={keepError} />
      {#if keepSaved}<p role="status">{t('poolsettings.keepSaved')}</p>{/if}
      <Button onclick={saveKeep} busy={busy === 'keep'} disabled={busy !== null || !canAct()}>{t('poolsettings.saveKeep')}</Button>
    </section>

    <section>
      <h2>{t('poolsettings.access')}</h2>
      <p>{pool.open ? t('poolsettings.openHelp') : t('poolsettings.closedHelp')}</p>
      <Button onclick={toggleOpen} busy={busy === 'open'} disabled={busy !== null || !canAct()}>
        {pool.open ? t('poolsettings.close') : t('poolsettings.open')}
      </Button>
    </section>

    <section>
      <h2>{t('poolsettings.members')}</h2>
      {#if others.length === 0}
        <p>{t('poolsettings.noOthers')}</p>
      {:else}
        <ul>
          {#each others as m (m.device)}
            <li>
              <span class="name">{m.name || m.device}</span>
              <Button variant="danger" onclick={() => (removeTarget = m)} disabled={busy !== null || !canAct()}>{t('poolsettings.removeMember')}</Button>
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section>
      <Button variant="danger" onclick={() => (confirmLeave = true)} disabled={busy !== null || !canAct()}>{t('poolsettings.leave')}</Button>
    </section>
  {/if}

  <ConfirmDialog open={confirmLeave} title={t('poolsettings.leaveTitle', { pool: pool.name })}
          confirmLabel={t('poolsettings.leaveConfirm')} danger busy={busy === 'leave'} onconfirm={leave} oncancel={() => (confirmLeave = false)}>
    <p>{t('poolsettings.leaveText')}</p>
  </ConfirmDialog>
  <ConfirmDialog open={removeTarget !== null}
          title={t('poolsettings.removeTitle', { name: removeTarget?.name || removeTarget?.device || '', pool: pool.name })}
          confirmLabel={t('poolsettings.removeConfirm')} danger busy={busy === 'remove'} onconfirm={remove} oncancel={() => (removeTarget = null)}>
    <p>{t('poolsettings.removeText')}</p>
  </ConfirmDialog>
{/if}
