<!-- One file or folder. A click anywhere on it opens the folder, or the history of a file, which stands below it. -->
<script lang="ts">
  import type { Explorer } from '../../../lib/explorer.svelte';
  import { dayTime, statusText } from '../../../lib/explorerText';
  import { KindDir, KindLink, StatusDeleted, type BrowseEntry } from '../../../lib/gen/model';
  import { formatBytes, t } from '../../../lib/i18n/index.svelte';
  import type { RestoreFlow } from '../../../lib/restoreFlow.svelte';
  import { shownName } from '../../../lib/shownName';
  import Icon from '../../../lib/ui/Icon.svelte';
  import Phrase from '../../../lib/ui/Phrase.svelte';
  import History from './History.svelte';

  let { explorer, flow, entry, open }: { explorer: Explorer; flow: RestoreFlow; entry: BrowseEntry; open: boolean } = $props();

  const uid = $props.id();
  const name = $derived(shownName(entry.name));
  const kind = $derived(entry.kind === KindDir ? 'dir' : entry.kind === KindLink ? 'link' : 'file');
  const isDir = $derived(kind === 'dir');
  const controls = $derived(open ? `${uid}-history` : undefined);
  /** The length of a link's target says nothing to anybody. */
  const size = $derived(isDir ? t('versions.files', { count: entry.files }) : kind === 'link' ? '' : formatBytes(entry.size));
  // folders without a file in them have no time
  const changed = $derived(entry.mtime || !isDir ? dayTime(entry.mtime, { start: true }) : '');
  const status = $derived([kind === 'link' && t('explorer.kind.link'), statusText(entry)].filter(Boolean).join('. '));
  const folder = $derived(explorer.query ? entry.path.split('/').slice(0, -1).map(shownName).join(' / ') || shownName(explorer.pool) : '');

  // while an answer is on its way the row belongs to the question before
  const history = () => { if (!explorer.loading) explorer.toggle(entry.path); };
  const enter = () => { if (!explorer.loading) explorer.goDir(entry.path); };
</script>

<li class="entry" class:gone={entry.status === StatusDeleted} data-testid="file-row">
  <div class="row">
    <span class="icon"><Icon name={kind === 'dir' ? 'folder' : kind} size={22} />{#if kind !== 'link'}<span class="silent">{t(`explorer.kind.${kind}`)}</span>{/if}</span>
    <div class="what">
      <button type="button" class="name" onclick={isDir ? enter : history} aria-expanded={isDir ? undefined : open} aria-controls={isDir ? undefined : controls}
              aria-describedby={folder || status ? `${uid}-status` : undefined} data-testid="file-name"><bdi>{name}</bdi></button>
      {#if folder || status}
        <p id="{uid}-status" data-testid="file-status">
          {#if folder}<Phrase text={(mark) => t('explorer.in', { folder: mark(folder) })} />{status && '. '}{/if}{status}
        </p>
      {/if}
    </div>
    {#if changed}<span class="changed"><span class="silent">{t('explorer.column.changed')}: </span>{changed}</span>{/if}
    {#if size}<span class="size" class:first={!changed}><span class="silent">{t('explorer.column.size')}: </span>{size}</span>{/if}
    <button type="button" class="link" onclick={history} aria-expanded={open} aria-controls={controls} data-testid="file-history"
            aria-label={t(open ? 'explorer.historyCloseOf' : 'explorer.historyOf', { name })}><span>{t(open ? 'explorer.historyClose' : 'explorer.history')}</span></button>
  </div>
  {#if open}<History {explorer} {flow} {entry} id="{uid}-history" />{/if}
</li>

<style>
  li.entry { padding: 0; }
  /* No content-visibility: WebKitGTK takes the buttons of rows out of sight away from screen readers. */
  .row { position: relative; display: grid; grid-template-columns: 24px minmax(0, 1fr) 150px 110px 104px; gap: 0 14px; align-items: center; padding: 7px 18px; }
  .icon { display: grid; }
  .what { min-width: 0; }
  button { min-width: 44px; min-height: 44px; padding: 0; border: 0; background: none; color: inherit; font-weight: 600; cursor: pointer; }
  .name { width: 100%; padding: 8px 0; text-align: left; overflow-wrap: anywhere; }
  .name::after { content: ''; position: absolute; inset: 0; } /* the whole row is its target */
  bdi { white-space: pre-wrap; } /* several blanks are not one */
  /* around the button it would run through the line below the name */
  .name:focus-visible { outline: none; }
  .name:focus-visible bdi { outline: 3px solid var(--acc); outline-offset: 2px; }
  .name:hover bdi { text-decoration: underline; text-underline-offset: 4px; }
  p { margin: -8px 0 8px; color: var(--mut); font-size: 13px; overflow-wrap: anywhere; }
  .changed, .size { color: var(--mut); }
  .changed { grid-column: 3; }
  .size { grid-column: 4; }
  .link { grid-column: 5; }
  .size, .link { text-align: right; }
  .link { position: relative; text-decoration: underline; text-decoration-color: var(--mut); text-underline-offset: 4px; }
  .link:hover { text-decoration-color: currentColor; }
  .gone { color: var(--mut); }
  .gone .name { font-weight: 400; }
  /* the window can be too narrow for all columns: time and size go below the name */
  @media (max-width: 960px) {
    .row { grid-template-columns: 24px auto minmax(0, 1fr) auto; }
    .icon { grid-row: 1; align-self: start; margin-top: 11px; }
    .what { grid-column: 2 / 4; }
    .changed { grid-area: 2 / 2; }
    .size { grid-area: 2 / 3; text-align: left; }
    .size.first { grid-column: 2 / 4; }
    .changed, .size { padding-bottom: 8px; margin-top: -6px; font-size: 13px; }
    .link { grid-area: 1 / 4 / 3; }
  }
</style>
