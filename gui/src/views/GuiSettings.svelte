<script lang="ts">
  import { t, languages, setLanguage } from '../lib/i18n/index.svelte';
  import { onDestroy } from 'svelte';
  import { ApiError, toApiError, status, updateCheck, updateSettings } from '../lib/api';
  import { formatDate } from '../lib/i18n/index.svelte';
  import { updateStore } from '../lib/stores/update.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import type { UpdateView } from '../lib/gen/model';
  import UpdateBanner from './parts/UpdateBanner.svelte';
  import { ipc, type GuiSettings, type AppInfo } from '../lib/ipc';
  import { applySettings, refreshTray } from '../lib/desktop.svelte';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  const updates = updateStore();
  onDestroy(updates.dispose);
  let updateError = $state<ApiError | null>(null);
  let asking = $state(false);

  async function switchDaily(box: HTMLInputElement) {
    await askUpdates(() => updateSettings({ enabled: box.checked }));
    box.checked = updates.value?.enabled ?? box.checked; // also when it did not work
  }

  async function askUpdates(what: () => Promise<UpdateView>) {
    asking = true;
    updateError = null;
    try {
      await what();
    } catch (e) {
      updateError = toApiError(e);
    }
    await updates.reload();
    asking = false;
  }

  let s = $state<GuiSettings | null>(null); // the form
  let savedSettings: GuiSettings | null = null; // what gui.json holds (plain object)
  let info = $state<AppInfo | null>(null);
  let daemonVersion = $state('—');
  let apiLevel = $state('—');
  let pathError = $state('');
  let error = $state<ApiError | null>(null);
  let saved = $state(false);
  let busy = $state(false);

  $effect(() => {
    let live = true;
    Promise.all([ipc.getSettings(), ipc.appInfo()]).then(([gs, ai]) => {
      if (!live) return;
      savedSettings = { ...gs };
      s = { ...gs };
      info = ai;
    }, (e) => { if (live) error = toApiError(e); });
    status().then((st) => {
      if (!live) return;
      daemonVersion = st.version;
      apiLevel = String(st.api_level ?? 1);
    }, () => { /* daemon down: both stay a dash */ });
    return () => { live = false; };
  });

  // The language is saved at once, on top of what is saved, so unsaved edits
  // of the other fields are neither written nor lost.
  async function changeLanguage(pref: string) {
    if (!s || !info || !savedSettings || busy) return;
    busy = true;
    saved = false;
    const prev = savedSettings.language;
    setLanguage(pref, info.system_locale);
    s.language = pref;
    try {
      const next: GuiSettings = { ...savedSettings, language: pref };
      await ipc.setSettings(next);
      savedSettings = next;
      error = null;
    } catch (e) {
      // not saved: go back to the language that is saved
      setLanguage(prev, info.system_locale);
      s.language = prev;
      error = toApiError(e);
      busy = false;
      return;
    }
    try {
      await refreshTray();
    } catch (e) {
      error = toApiError(e);
    } finally {
      busy = false;
    }
  }

  async function save() {
    if (!s || busy) return;
    saved = false;
    const next: GuiSettings = { ...s, blackup_path: s.blackup_path.trim() };
    if (!next.blackup_path.startsWith('/')) {
      pathError = t('guisettings.programAbsolute');
      return;
    }
    pathError = '';
    busy = true;
    try {
      await ipc.setSettings(next);
      savedSettings = next;
      applySettings({ ...next }); // notification toggles take effect at once
      error = null;
      saved = true;
    } catch (e) {
      error = toApiError(e);
    } finally {
      busy = false;
    }
  }
</script>

<h1>{t('guisettings.title')}</h1>
<ErrorText {error} />
{#if s}
  <div class="field">
    <label for="lang">{t('guisettings.language')}</label>
    <select id="lang" value={s.language} disabled={busy} onchange={(e) => changeLanguage((e.currentTarget as HTMLSelectElement).value)}>
      <option value="system">{t('guisettings.languageSystem')}</option>
      {#each languages as l (l.code)}<option value={l.code}>{l.name}</option>{/each}
    </select>
  </div>

  <Field id="prog" label={t('guisettings.program')} bind:value={s.blackup_path} error={pathError} mono />

  <label class="check"><input type="checkbox" bind:checked={s.autostart} /> {t('guisettings.autostart')}</label>
  <label class="check"><input type="checkbox" bind:checked={s.notify_alarms} /> {t('guisettings.notifyAlarms')}</label>
  <label class="check"><input type="checkbox" bind:checked={s.notify_conflicts} /> {t('guisettings.notifyConflicts')}</label>

  <Button onclick={save} {busy} disabled={busy}>{t('guisettings.save')}</Button>
  {#if saved}<p role="status">{t('guisettings.saved')}</p>{/if}
{/if}

<h2>{t('update.title')}</h2>
<UpdateBanner info={updates.value} />
{#if updates.value}
  {@const u = updates.value}
  <p data-testid="update-state">
    {#if !u.checked_at}{t('update.neverChecked')}
    {:else if u.available}{t('update.checkedAt', { when: formatDate(u.checked_at) })}
    {:else if u.latest === u.current}{t('update.upToDate', { when: formatDate(u.checked_at) })}
    {:else}{t('update.notOlder', { latest: u.latest, current: u.current })}{/if}
  </p>
  <Button variant="secondary" onclick={() => askUpdates(updateCheck)} busy={asking} disabled={asking || !canAct()} testid="update-check">{t('update.check')}</Button>
  <label class="check"><input type="checkbox" checked={u.enabled} disabled={asking || !canAct()}
    onchange={(e) => switchDaily(e.currentTarget as HTMLInputElement)} /> {t('update.daily')}</label>
  <p class="muted">{t('update.privacy')}</p>
{:else}
  <p class="muted">{t('update.unknown')}</p>
{/if}
<ErrorText error={updateError} />

<h2>{t('guisettings.versions')}</h2>
<dl>
  <dt>{t('guisettings.guiVersion')}</dt><dd>{info?.version ?? ''}</dd>
  <dt>{t('guisettings.daemonVersion')}</dt><dd>{daemonVersion}</dd>
  <dt>{t('guisettings.apiLevel')}</dt><dd>{apiLevel}</dd>
</dl>

<style>
  .muted { color: var(--muted); }
  .check { display: block; margin: 0.4rem 0; }
</style>
