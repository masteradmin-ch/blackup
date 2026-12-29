import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import AddPool from './AddPool.svelte';

let fake: FakeIpc;
beforeEach(() => {
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  location.hash = '#/add';
});

const create = () => screen.getByRole('link', { name: 'Create a new pool' });
const join = () => screen.getByRole('link', { name: 'Join with a code' });
const type = (id: string, value: string) => fireEvent.input(screen.getByTestId(id), { target: { value } });

describe('AddPool', () => {
  it('offers both ways, each with one sentence, and no form before one is chosen', () => {
    render(AddPool);
    expect(screen.getByRole('heading', { level: 1, name: 'Add pool' })).toBeInTheDocument();
    expect(create()).toHaveAttribute('href', '#/create');
    expect(create()).toHaveAttribute('data-testid', 'nav-create');
    expect(create()).toHaveAccessibleDescription('Share a folder of this device. You get a code for your other devices.');
    expect(join()).toHaveAttribute('href', '#/join');
    expect(join()).toHaveAttribute('data-testid', 'nav-join');
    expect(join()).toHaveAccessibleDescription('Get a pool from another device. You need its invite code.');
    expect(screen.queryByRole('form')).toBeNull();
    for (const l of [create(), join()]) expect(l).not.toHaveAttribute('aria-current');
  });

  it.each([
    ['create', 'Create a new pool', 'create-name', 'join-code'],
    ['join', 'Join with a code', 'join-code', 'create-name'],
  ] as const)('way %s preselects its form', (way, name, shown, hidden) => {
    render(AddPool, { way });
    expect(screen.getByRole('link', { name })).toHaveAttribute('aria-current', 'page');
    expect(screen.getAllByRole('link').filter((l) => l.hasAttribute('aria-current'))).toHaveLength(1);
    expect(screen.getByRole('form', { name })).toContainElement(screen.getByTestId(shown));
    expect(screen.getByTestId(shown)).toBeVisible();
    expect(screen.getByTestId(hidden)).not.toBeVisible();
    expect(screen.getAllByRole('form')).toHaveLength(1);
  });

  it('keeps what was typed when the way is switched', async () => {
    const { rerender } = render(AddPool, { way: 'create' });
    await type('create-name', 'photos');
    await type('create-folder', '/home/u/photos');
    await rerender({ way: 'join' });
    await type('join-code', 'BLK1-ABCD');
    await type('join-folder', '/home/u/docs');
    await type('join-name', 'papers');
    await rerender({ way: undefined });
    await rerender({ way: 'create' });
    expect(screen.getByTestId('create-name')).toHaveValue('photos');
    expect(screen.getByTestId('create-folder')).toHaveValue('/home/u/photos');
    await rerender({ way: 'join' });
    expect(screen.getByTestId('join-code')).toHaveValue('BLK1-ABCD');
    expect(screen.getByTestId('join-folder')).toHaveValue('/home/u/docs');
    expect(screen.getByTestId('join-name')).toHaveValue('papers');
  });

  it('has forgotten the code once the page was left', async () => {
    const first = render(AddPool, { way: 'join' });
    await type('join-code', 'BLK1-SECRET');
    first.unmount();
    render(AddPool, { way: 'join' });
    expect(screen.getByTestId('join-code')).toHaveValue('');
  });

  it('refused while paused: "Resume", and then the same code works', async () => {
    const code = { kind: 'conflict', message: 'syncing is paused on this device; resume it first', code: 'paused' };
    fake.fail('POST', '/v1/join', code).fail('POST', '/v1/pools', code).on('POST', '/v1/resume', { paused: false });
    const { rerender } = render(AddPool, { way: 'create' });
    await type('create-name', 'photos');
    await type('create-folder', '/home/u/photos');
    await fireEvent.click(screen.getByTestId('create-submit'));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Syncing is paused.');
    await rerender({ way: 'join' });
    await type('join-code', 'BLK1-ABCD');
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    await fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    await settle();
    expect(screen.getByRole('alert')).toHaveTextContent('Please try again.');
    expect(screen.getByTestId('join-code')).toHaveValue('BLK1-ABCD');
    fake.on('POST', '/v1/join', { id: 'p9' });
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    expect(fake.calls.at(-1)).toMatchObject({ path: '/v1/join', body: { code: 'BLK1-ABCD' } });
    expect(location.hash).toBe('#/pool/p9');
    expect(screen.getByTestId('create-name')).toHaveValue('photos');
  });

  it('a failure of the whole form shows below its button, and the code stays out of address and title', async () => {
    fake.fail('POST', '/v1/join', { kind: 'internal', message: 'no answer from the other device', code: null });
    location.hash = '#/join';
    render(AddPool, { way: 'join' });
    await type('join-code', 'BLK1-SECRET');
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    const error = screen.getByRole('alert');
    expect(error).toHaveTextContent('no answer from the other device');
    expect(screen.getByTestId('join-submit').compareDocumentPosition(error)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(location.hash + document.title).not.toContain('SECRET');
  });
});
