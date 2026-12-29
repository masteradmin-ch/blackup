<!-- The hub's backup settings of one pool: to change if the hub allows it, else to read. -->
<script lang="ts">
  import { untrack } from 'svelte';
  import { t, type Key } from '../lib/i18n/index.svelte';
  import { type ApiError, hubBackupSet, toApiError } from '../lib/api';
  import { canAct } from '../lib/stores/connection.svelte';
  import { parseDuration, durationInput } from '../lib/duration';
  import type { HubBackupPool, RemoteSettingsLimits, BackupSettings, BackupSettingsPatch } from '../lib/gen/model';
  import Button from '../lib/ui/Button.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { pool, allowed, limits, stale = false, onsaved, ondenied }: {
    pool: HubBackupPool; allowed: boolean; limits: RemoteSettingsLimits;
    stale?: boolean; // the last reload failed: the data is old, saving is off
    onsaved: () => void; ondenied: () => void;
  } = $props();

  type K = keyof BackupSettings;
  const DURATIONS: K[] = ['quiet_s', 'max_interval_s', 'keep_within_s'];
  const FIELDS: K[] = ['quiet_s', 'max_interval_s', 'keep_within_s', 'keep_daily', 'keep_weekly', 'keep_monthly', 'shrink_guard_pct'];
  // shrink guard 0 would switch the guard off, which a member may not do;
  // quiet and max interval have fixed floors on the hub (Task 103)
  const MIN: Partial<Record<K, number>> = $derived({
    quiet_s: 60, max_interval_s: 3600,
    keep_within_s: limits.min_keep_within_s, keep_daily: limits.min_keep_daily, keep_weekly: limits.min_keep_weekly,
    keep_monthly: limits.min_keep_monthly, shrink_guard_pct: Math.max(limits.min_shrink_guard_pct, 1),
  });
  const MAX: Partial<Record<K, number>> = $derived({ quiet_s: limits.max_quiet_s, max_interval_s: limits.max_max_interval_s, shrink_guard_pct: 100 });

  const show = (k: K, n: number) => (DURATIONS.includes(k) ? durationInput(n) : String(n));
  // `values` is what the fields show; `filled` is the text each field was last filled from.
  // A field differing from `filled` is dirty (edited by the user); only dirty fields are sent,
  // and clean fields follow every reload of the hub's values.
  const fill = () => Object.fromEntries(FIELDS.map((k) => [k, show(k, pool.settings.effective[k])])) as Record<K, string>;
  // svelte-ignore state_referenced_locally
  let values = $state<Record<K, string>>(fill());
  // svelte-ignore state_referenced_locally
  let filled = $state<Record<K, string>>(fill());
  $effect(() => {
    const fresh = fill();
    untrack(() => {
      for (const k of FIELDS) {
        if (values[k] === filled[k]) values[k] = fresh[k];
        filled[k] = fresh[k];
      }
    });
  });
  let fieldErrors = $state<Partial<Record<K, string>>>({});
  let error = $state<ApiError | null>(null);
  let saving = $state(false);
  let notice = $state('');

  function parse(k: K, s: string): number | null {
    if (DURATIONS.includes(k)) return parseDuration(s);
    return /^\d+$/.test(s.trim()) ? Number(s.trim()) : null;
  }

  function hint(k: K): string {
    if (!allowed) return '';
    const parts: string[] = [];
    const min = MIN[k], max = MAX[k];
    if (min !== undefined && min > 0) parts.push(t('backup.minHint', { min: show(k, min) }));
    if (max !== undefined && k !== 'shrink_guard_pct') parts.push(t('backup.maxHint', { max: show(k, max) }));
    return parts.join(', ');
  }

  async function save() {
    if (saving || stale) return;
    notice = '';
    error = null;
    const patch: BackupSettingsPatch = {};
    const errs: Partial<Record<K, string>> = {};
    for (const k of FIELDS) {
      if (values[k] === filled[k]) continue; // untouched: neither sent nor checked
      const n = parse(k, values[k]);
      if (n === null) { errs[k] = DURATIONS.includes(k) ? t('backup.badDuration') : t('form.wholeNumber'); continue; }
      if (n === pool.settings.effective[k]) continue;
      const min = MIN[k], max = MAX[k];
      if (min !== undefined && n < min) { errs[k] = t('backup.belowMin', { min: show(k, min) }); continue; }
      if (max !== undefined && n > max) { errs[k] = t('backup.aboveMax', { max: show(k, max) }); continue; }
      patch[k] = n;
    }
    fieldErrors = errs;
    if (Object.keys(errs).length > 0) return;
    if (Object.keys(patch).length === 0) { notice = t('backup.nothingChanged'); return; }
    saving = true;
    try {
      await hubBackupSet({ pool_id: pool.pool_id, patch });
      for (const k of Object.keys(patch) as K[]) filled[k] = values[k]; // now clean; the reload brings the canonical text
      onsaved();
      notice = t('backup.saved');
    } catch (e) {
      const err = toApiError(e);
      if (err.code === 'remote_settings_denied') ondenied();
      else error = err;
    } finally {
      saving = false;
    }
  }
</script>

<form aria-label={t('backup.settingsOf', { pool: pool.pool })} onsubmit={(e) => { e.preventDefault(); void save(); }} novalidate>
  {#if !allowed}<p class="muted">{t('backup.onlyOnHub')}</p>{/if}
  <div class="fields">
    {#each FIELDS as k (k)}
      {#if allowed}
        <Field id={`${pool.pool_id}-${k}`} label={t(`backup.field.${k}` as Key)} bind:value={values[k]}
          hint={hint(k)} error={fieldErrors[k] ?? ''} />
      {:else}
        <Field id={`${pool.pool_id}-${k}`} label={t(`backup.field.${k}` as Key)} value={show(k, pool.settings.effective[k])} readonly />
      {/if}
    {/each}
  </div>
  {#if allowed}
    <div class="save">
      <Button type="submit" variant="secondary" busy={saving} disabled={saving || stale || !canAct()}>{t('backup.save')}</Button>
      {#if notice}<p role="status">{notice}</p>{/if}
    </div>
    <ErrorText {error} reveal />
  {/if}
</form>

<style>
  form { display: flex; flex-direction: column; gap: 14px; }
  p, form :global(.error-text) { margin: 0; }
  form :global(.error-text) { color: var(--warn); overflow-wrap: anywhere; }
  form :global(input:read-only) { border-color: var(--line); }
  .muted { color: var(--mut); overflow-wrap: anywhere; }
  .fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr)); gap: 4px 16px; }
  /* label, input and hint of a row in three common lines, also when one label wraps */
  .fields :global(.field) { display: grid; grid-row: span 3; grid-template-rows: subgrid; margin: 0 0 10px; }
  .fields :global(label) { align-self: end; }
  .save { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
</style>
