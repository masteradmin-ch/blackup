import { it, expect } from 'vitest';
import { render, screen, waitFor } from '@testing-library/svelte';
import StartDaemon from './StartDaemon.svelte';
import { setIpc } from '../../lib/ipc';
import { makeFakeIpc, settle } from '../../test/fakeIpc';
import { changeSettings } from '../../lib/settings';
import { t } from '../../lib/i18n/index.svelte';

// the settings page has a field for the same path
it('a path saved elsewhere reaches the untouched field', async () => {
  setIpc(makeFakeIpc());
  render(StartDaemon);
  const field = screen.getByLabelText(t('banner.down.path'));
  await waitFor(() => expect(field).toHaveValue('/home/u/.local/bin/blackup'));
  await changeSettings({ blackup_path: '/opt/new' });
  await settle();
  expect(field).toHaveValue('/opt/new');
});
