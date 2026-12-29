<!-- What can be set for one pool. The page around it keeps the pool current. -->
<script lang="ts">
  import { tick, untrack, type Snippet } from 'svelte';
  import { ApiError, closePool, getIgnores, leavePool, openPool, removeMember, setIgnores, setPoolSettings, toApiError } from '../lib/api';
  import type { MemberView, PoolDetail } from '../lib/gen/model';
  import { t } from '../lib/i18n/index.svelte';
  import { canAct } from '../lib/stores/connection.svelte';
  import { reloadTopics } from '../lib/stores/topics.svelte';
  import Button from '../lib/ui/Button.svelte';
  import ConfirmDialog from '../lib/ui/ConfirmDialog.svelte';
  import Field from '../lib/ui/Field.svelte';
  import ErrorText from './parts/ErrorText.svelte';

  let { ref, pool, current, onleft }: {
    ref: string;
    pool: PoolDetail;
    /** false: what is known of the pool may be outdated */
    current: boolean;
    onleft: (note: string) => void;
  } = $props();

  type Action = 'open' | 'ignores' | 'keep' | 'remove' | 'leave';
  const DAY = 86400;
  const uid = $props.id();

  const member = $derived(pool.status === 'member');
  const others = $derived((pool.member_list ?? []).filter((m) => !m.self));

  // The fields, and what they were filled with last: a field the user has not
  // touched follows the pool, a half-typed one stays. Only a new value of the
  // pool fills one: after a save the pool may still have the old value.
  const patternsOf = () => pool.ignores?.join('\n'); // undefined: not known
  const daysOf = (seconds: number | undefined) => (seconds === undefined ? undefined : String(Math.round(seconds / DAY)));
  // (nothing seen yet: not known, which must not look like an empty list)
  let patternsSeen = $state(untrack(patternsOf));
  let patterns = $state(untrack(() => patternsSeen ?? ''));
  let patternsFilled = untrack(() => patterns);
  let daysSeen = $state(untrack(() => daysOf(pool.keep_versions_s)));
  let days = $state<string | number | undefined>(untrack(() => daysSeen ?? ''));
  let daysFilled = untrack(() => String(days));
  const daysText = () => String(days ?? '').trim(); // a number field gives a number, or nothing
  function fillPatterns(text: string) { patterns = patternsFilled = text; }
  function fillDays(text: string) { days = daysFilled = text; }
  $effect(() => {
    const [p, d] = [patternsOf(), daysOf(pool.keep_versions_s)];
    untrack(() => {
      if (p !== undefined && p !== patternsSeen) {
        patternsSeen = p;
        if (patterns === patternsFilled) fillPatterns(p);
        // the open note shows the newest list: that is what a second save replaces
        if (changedList !== null) changedList = patternsFilled = p;
      }
      if (d !== undefined && d !== daysSeen) {
        daysSeen = d;
        if (daysText() === daysFilled) fillDays(d);
      }
    });
  });
  /** The newest list, once a save found it was no longer the one the field was filled with. */
  let changedList = $state<string | null>(null);
  let area = $state<HTMLTextAreaElement | null>(null);
  function useChanged() {
    fillPatterns(changedList ?? '');
    changedList = null;
    area?.focus(); // the button is gone
  }

  let busy = $state<Action | null>(null);
  let failed = $state.raw<{ action: Action; error: ApiError } | null>(null);
  let saved = $state<Action | null>(null);
  let confirmLeave = $state(false);
  let removeTarget = $state.raw<MemberView | null>(null);
  const locked = $derived(busy !== null || !canAct());

  // one action at a time; its error shows at its button
  async function run(action: Action, fn: () => Promise<void>) {
    if (busy) return;
    busy = action;
    failed = null;
    saved = null;
    try {
      await fn();
    } catch (e) {
      failed = { action, error: toApiError(e) };
    } finally {
      busy = null;
    }
  }
  // the watch reports it too, but maybe only later
  const reload = () => reloadTopics(['pools']);

  function saveIgnores() {
    const list = patterns.split('\n').map((l) => l.trim()).filter((l) => l !== '');
    return run('ignores', async () => {
      // it counts for the whole pool: what another device added must not go unseen
      const now = (await getIgnores(ref)).join('\n');
      if (now !== patternsFilled && now !== list.join('\n')) {
        changedList = patternsFilled = now;
        return;
      }
      fillPatterns((await setIgnores(ref, list)).join('\n'));
      changedList = null;
      saved = 'ignores';
      void reload();
    });
  }

  function saveKeep() {
    // untouched: the stored value stays, it may not be a whole number of days
    if (daysText() === daysFilled) {
      if (failed?.action === 'keep') failed = null;
      return;
    }
    return run('keep', async () => {
      const n = Number(daysText());
      if (daysText() === '' || !Number.isInteger(n) || n < 0) throw new ApiError('usage', t('form.wholeNumber'));
      fillDays(daysOf((await setPoolSettings(ref, { keep_versions_s: n * DAY })).keep_versions_s) ?? daysText());
      saved = 'keep';
      void reload();
    });
  }

  const toggleOpen = () => run('open', async () => {
    await (pool.open ? closePool(ref) : openPool(ref));
    await reload();
  });

  // the dialog and maybe the button behind it are gone: go on at the title of the group
  async function focusTitle(action: Action) {
    await tick();
    document.getElementById(`${uid}-${action}`)?.focus();
  }

  async function leave() {
    await run('leave', async () => onleft((await leavePool(ref)).note ?? ''));
    confirmLeave = false;
    await focusTitle('leave'); // after a failure; otherwise the page has replaced this one
  }

  async function remove() {
    const target = removeTarget;
    if (!target) return;
    await run('remove', async () => {
      await removeMember(ref, target.device);
      removeTarget = null;
      await reload();
    });
    removeTarget = null;
    await focusTitle('remove');
  }
</script>

<!-- action stands beside the text, more below it -->
{#snippet group(id: Action, title: string, hint: string, action: Snippet | null, more: Snippet | null)}
  <section aria-labelledby="{uid}-{id}">
    <div class="row">
      <div class="text"><h2 id="{uid}-{id}" tabindex="-1">{title}</h2><p>{hint}</p></div>
      {@render action?.()}
    </div>
    {@render more?.()}
    {#if failed?.action === id}<ErrorText error={failed.error} />{/if}
  </section>
{/snippet}

{#snippet openButton()}
  <Button variant="secondary" onclick={toggleOpen} busy={busy === 'open'} disabled={locked}>
    {pool.open ? t('poolsettings.close') : t('poolsettings.open')}
  </Button>
{/snippet}

{#snippet ignoresForm()}
  <div class="field">
    <label for="ignores">{t('ignores.label')}</label>
    <textarea id="ignores" class="mono" rows="6" bind:value={patterns} bind:this={area} oninput={() => (saved = null)}
              disabled={patternsSeen === undefined} aria-describedby={patternsSeen === undefined ? 'ignores-unknown' : undefined}></textarea>
    {#if patternsSeen === undefined}<p class="muted" id="ignores-unknown">{t('ignores.unknown')}</p>{/if}
  </div>
  {#if changedList !== null}
    <div class="changed" role="alert">
      <p>{t('ignores.changed')}</p>
      <p>{t('ignores.now')}{#if !changedList}{' '}{t('ignores.empty')}{/if}</p>
      {#if changedList}<pre class="mono">{changedList}</pre>{/if}
      <Button variant="secondary" onclick={useChanged} disabled={busy !== null}>{t('ignores.use')}</Button>
    </div>
  {/if}
  <div class="row">
    <Button variant="secondary" onclick={saveIgnores} busy={busy === 'ignores'} disabled={locked || patternsSeen === undefined}>{t('ignores.save')}</Button>
    {#if saved === 'ignores'}<p role="status">{t('ignores.saved')}</p>{/if}
  </div>
{/snippet}

{#snippet keepForm()}
  <div class="keep" oninput={() => (saved = null)}>
    <Field id="keep" label={t('poolsettings.keepVersionsDays')} type="number" bind:value={days}
           disabled={daysSeen === undefined} hint={daysSeen === undefined ? t('poolsettings.keepUnknown') : ''}>
      <Button variant="secondary" onclick={saveKeep} busy={busy === 'keep'} disabled={locked || daysSeen === undefined}>{t('poolsettings.saveKeep')}</Button>
      {#if saved === 'keep'}<p role="status">{t('poolsettings.keepSaved')}</p>{/if}
    </Field>
  </div>
{/snippet}

{#snippet memberRows()}
  {#if others.length === 0}
    <p class="muted">{current && pool.member_list ? t('poolsettings.noOthers') : t('board.unknown')}</p>
  {:else}
    <ul>
      {#each others as m (m.device)}
        <li class="row">
          <span class="text" title={m.device}><bdi>{m.name || m.device}</bdi></span>
          <Button variant="danger" onclick={() => (removeTarget = m)} disabled={locked}
                  label={`${t('poolsettings.removeMember')}: ${m.name || m.device}`}>{t('poolsettings.removeMember')}</Button>
        </li>
      {/each}
    </ul>
  {/if}
{/snippet}

{#snippet leaveButton()}
  <Button variant="danger" onclick={() => (confirmLeave = true)} disabled={locked}>{t('poolsettings.leave')}</Button>
{/snippet}

<div class="panel">
  {#if member}
    {@render group('open', t('poolsettings.access'), pool.open ? t('poolsettings.openHelp') : t('poolsettings.closedHelp'), openButton, null)}
    {@render group('ignores', t('ignores.title'), t('ignores.help'), null, ignoresForm)}
    {@render group('keep', t('poolsettings.keepTitle'), t('poolsettings.keepHelp'), null, keepForm)}
    {@render group('remove', t('poolsettings.members'), t('poolsettings.membersHelp'), null, memberRows)}
  {/if}
  {@render group('leave', t('poolsettings.leave'), t('poolsettings.leaveHelp'), leaveButton, null)}
</div>

<ConfirmDialog open={confirmLeave} title={t('poolsettings.leaveTitle', { pool: pool.name })}
               confirmLabel={t('poolsettings.leaveConfirm')} danger busy={busy === 'leave'} onconfirm={leave} oncancel={() => (confirmLeave = false)}>
  <p>{t('poolsettings.leaveText')}</p>
</ConfirmDialog>
<ConfirmDialog open={removeTarget !== null}
               title={t('poolsettings.removeTitle', { name: removeTarget?.name || removeTarget?.device || '', pool: pool.name })}
               confirmLabel={t('poolsettings.removeConfirm')} danger busy={busy === 'remove'} onconfirm={remove} oncancel={() => (removeTarget = null)}>
  <p>{t('poolsettings.removeText')}</p>
</ConfirmDialog>

<style>
  section { display: flex; flex-direction: column; gap: 12px; }
  h2 { margin: 0; font-size: 15px; }
  p { margin: 0; }
  .row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .text { flex: 1 1 260px; min-width: 0; overflow-wrap: anywhere; }
  .text p, .muted { color: var(--mut); }
  section :global(.field) { margin: 0; }
  .keep :global(.field-row) { flex-wrap: wrap; align-items: center; gap: 8px 16px; }
  .keep :global(input) { flex: 0 1 140px; }
  section :global(.error-text) { margin: 0; color: var(--warn); overflow-wrap: anywhere; }
  .changed { display: flex; flex-direction: column; align-items: flex-start; gap: 8px; padding-left: 12px; border-left: 3px solid var(--warn); }
  pre { max-width: 100%; max-height: 160px; margin: 0; overflow: auto; }
  ul { list-style: none; margin: 0; padding: 0; }
  li { padding: 8px 0; border-top: 1px solid var(--line); }
  li:last-child { padding-bottom: 0; }
</style>
