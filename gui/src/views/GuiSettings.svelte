<!-- What this window keeps in gui.json: the sections "Appearance", "Start and notifications" and "Advanced". -->
<script lang="ts">
  import { onDestroy, type Snippet } from 'svelte';
  import { ApiError, toApiError } from '../lib/api';
  import { applySettings, refreshTray } from '../lib/desktop.svelte';
  import { languages, setLanguage, t } from '../lib/i18n/index.svelte';
  import { ipc, type AppInfo, type GuiSettings, type Theme } from '../lib/ipc';
  import { changeSettings, onSettingsSaved } from '../lib/settings';
  import { applyTheme } from '../lib/theme.svelte';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import Panel from '../lib/ui/Panel.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  /** middle: the sections that stand between these ones. */
  let { middle }: { middle?: Snippet } = $props();

  const THEMES = [['system', 'settings.themeSystem'], ['light', 'settings.themeLight'], ['dark', 'settings.themeDark']] as const;
  const SWITCHES = [['autostart', 'guisettings.autostart'], ['notify_alarms', 'guisettings.notifyAlarms'], ['notify_conflicts', 'guisettings.notifyConflicts']] as const;
  type Switch = (typeof SWITCHES)[number][0];

  let s = $state<GuiSettings | null>(null);
  let info: AppInfo | null = null;
  let loadError = $state<ApiError | null>(null);
  let savedLanguage = '';
  let savedTheme: Theme = 'system';

  async function load() {
    loadError = null;
    try {
      const [gs, ai] = await Promise.all([ipc.getSettings(), ipc.appInfo()]);
      info = ai;
      savedLanguage = gs.language;
      savedTheme = gs.theme;
      for (const [key] of SWITCHES) savedSwitches[key] = gs[key];
      path = savedPath = gs.blackup_path;
      s = { ...gs };
    } catch (e) {
      loadError = toApiError(e);
    }
  }
  void load();

  // Appearance: shown at once, saved at once; what cannot be saved goes back.
  let lookError = $state<ApiError | null>(null);
  let switching = $state(false);

  async function changeLanguage(pref: string) {
    if (!s || !info || switching) return;
    switching = true;
    lookError = null;
    setLanguage(pref, info.system_locale);
    s.language = pref;
    try {
      await changeSettings({ language: pref });
      savedLanguage = pref;
      await refreshTray();
    } catch (e) {
      if (savedLanguage !== pref) {
        setLanguage(savedLanguage, info.system_locale);
        s.language = savedLanguage;
      }
      lookError = toApiError(e);
    } finally {
      switching = false;
    }
  }

  async function changeTheme(theme: Theme) {
    if (!s) return;
    lookError = null;
    applyTheme(theme);
    s.theme = theme;
    try {
      await changeSettings({ theme });
      savedTheme = theme;
    } catch (e) {
      lookError = toApiError(e);
      if (s.theme !== theme) return; // another one was picked meanwhile
      applyTheme(savedTheme);
      s.theme = savedTheme;
    }
  }

  // Start and notifications: each switch is saved by itself.
  let switchError = $state<ApiError | null>(null);
  let switched = $state(false);
  // what gui.json holds, and the latest click on each switch: only its outcome counts
  const savedSwitches: Record<Switch, boolean> = { autostart: false, notify_alarms: false, notify_conflicts: false };
  const clicks: Record<Switch, number> = { autostart: 0, notify_alarms: 0, notify_conflicts: 0 };

  async function flip(key: Switch, on: boolean) {
    if (!s) return;
    switchError = null;
    switched = false;
    s[key] = on;
    const mine = ++clicks[key];
    try {
      applySettings(await changeSettings({ [key]: on })); // notification switches take effect at once
      savedSwitches[key] = on;
      switched = true;
    } catch (e) {
      switchError = toApiError(e);
    }
    if (mine === clicks[key]) s[key] = savedSwitches[key];
  }

  // Advanced
  let path = $state('');
  let pathError = $state('');
  let pathSaved = $state(false);
  let saving = $state(false);
  // the "not running" banner saves the path too: an untouched field follows
  let savedPath = '';
  onDestroy(onSettingsSaved((now) => {
    if (path === savedPath) path = now.blackup_path;
    savedPath = now.blackup_path;
  }));

  async function savePath() {
    if (!s || saving) return;
    pathSaved = false;
    const sent = path;
    const blackup_path = sent.trim();
    if (!blackup_path.startsWith('/')) {
      pathError = t('guisettings.programAbsolute');
      return;
    }
    pathError = '';
    saving = true;
    try {
      applySettings(await changeSettings({ blackup_path }));
      if (path === sent) path = blackup_path;
      pathSaved = true;
    } catch (e) {
      pathError = toApiError(e).message;
    } finally {
      saving = false;
    }
  }
</script>

{#if loadError}
  <div class="row">
    <ErrorText error={loadError} />
    <Button variant="secondary" onclick={() => void load()}>{t('common.retry')}</Button>
  </div>
{/if}

{#if s}
  <Panel title={t('settings.appearance')} hint={t('settings.appearanceHint')}>
    <div class="row">
      <label class="name" for="lang">{t('guisettings.language')}</label>
      <select id="lang" value={s.language} disabled={switching} onchange={(e) => changeLanguage(e.currentTarget.value)}>
        <option value="system">{t('guisettings.languageSystem')}</option>
        {#each languages as l (l.code)}<option value={l.code}>{l.name}</option>{/each}
      </select>
    </div>
    <fieldset class="row">
      <!-- a legend cannot stand in the row, so the visible name is a second, silent one -->
      <legend class="silent">{t('settings.theme')}</legend>
      <span class="name" aria-hidden="true">{t('settings.theme')}</span>
      <span class="choice">
        {#each THEMES as [theme, key] (theme)}
          <label><input type="radio" name="theme" value={theme} checked={s.theme === theme} onchange={() => changeTheme(theme)} /><span>{t(key)}</span></label>
        {/each}
      </span>
    </fieldset>
    {#if lookError}<ErrorText error={lookError} reveal />{/if}
  </Panel>

  <Panel title={t('settings.start')} hint={t('settings.startHint')}>
    <div>
      {#each SWITCHES as [key, label] (key)}
        <label class="check"><input type="checkbox" checked={s[key]} onchange={(e) => flip(key, e.currentTarget.checked)} /> {t(label)}</label>
      {/each}
      {#if switched}<p class="said" role="status">{t('guisettings.saved')}</p>{/if}
      <ErrorText error={switchError} reveal />
    </div>
  </Panel>
{/if}

{@render middle?.()}

{#if s}
  <Panel title={t('settings.advanced')} hint={t('settings.advancedHint')}>
    <form class="part" onsubmit={(e) => { e.preventDefault(); void savePath(); }} oninput={() => (pathSaved = false)} novalidate>
      <Field id="prog" label={t('guisettings.program')} hint={t('settings.programHint')} bind:value={path} error={pathError} mono>
        <Button type="submit" variant="secondary" busy={saving}>{t('guisettings.save')}</Button>
      </Field>
      {#if pathSaved}<p role="status">{t('guisettings.saved')}</p>{/if}
    </form>
  </Panel>
{/if}

<style>
  .name { flex: 1 1 220px; font-weight: 600; }
  select { min-height: 44px; min-width: 200px; padding: 0 12px; border: 1px solid var(--mut); border-radius: var(--r); background: var(--bg); color: var(--ink); }
  fieldset { border: 0; border-top: 1px solid var(--line); min-width: 0; }
  .silent { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
  /* one of several, side by side; the radios lie invisible on their names */
  .choice { display: flex; border: 1px solid var(--line); border-radius: var(--r); overflow: hidden; }
  .choice label { position: relative; display: flex; }
  .choice input { position: absolute; inset: 0; width: 100%; height: 100%; margin: 0; opacity: 0; cursor: pointer; }
  .choice span { display: flex; align-items: center; min-height: 44px; padding: 0 16px; font-weight: 600; }
  .choice input:checked + span { background: var(--acc); color: var(--accfg); }
  .choice input:focus-visible + span { outline: 3px solid var(--acc); outline-offset: -5px; }
  .choice input:checked:focus-visible + span { outline-color: var(--accfg); }
  .said { margin: 0; color: var(--mut); }
</style>
