import { it, expect } from 'vitest';
import { render, screen } from '@testing-library/svelte';
import Traffic from './Traffic.svelte';
import { setIpc } from '../lib/ipc';
import { makeFakeIpc } from '../test/fakeIpc';
import { t, formatBytes } from '../lib/i18n/index.svelte';

it('shows traffic per device and the note', async () => {
  setIpc(makeFakeIpc({ 'GET /v1/stats': () => ({ note: 'per connection, not per pool', devices: [
    { device: 'L', name: 'laptop', today: { in: 1024, out: 0 }, week: { in: 2048, out: 10 }, total: { in: 4096, out: 20 } } ] }) }));
  render(Traffic);
  expect(await screen.findByText('laptop')).toBeTruthy();
  expect(screen.getByText('per connection, not per pool')).toBeTruthy();
  expect(screen.getAllByText((c) => c.includes(formatBytes(4096))).length).toBeGreaterThan(0);
});

it('says when there was no traffic yet', async () => {
  setIpc(makeFakeIpc({ 'GET /v1/stats': () => ({ note: '', devices: [] }) }));
  render(Traffic);
  expect(await screen.findByText(t('traffic.empty'))).toBeTruthy();
});
