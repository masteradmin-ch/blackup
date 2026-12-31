import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import CreatePool from './CreatePool.svelte';

let fake: FakeIpc;
beforeEach(() => {
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  location.hash = '#/create';
});
afterEach(() => vi.restoreAllMocks());

describe('CreatePool', () => {
  it('picks the folder via the dialog and creates the pool', async () => {
    fake.folder = '/home/u/Müller';
    fake.on('POST', '/v1/pools', { pool: { id: 'p1', name: 'docs' }, code: 'BLK1-X' });
    render(CreatePool);
    await fireEvent.input(screen.getByTestId('create-name'), { target: { value: '  docs ' } });
    await fireEvent.click(screen.getByTestId('create-choose'));
    await settle();
    expect(screen.getByTestId('create-folder')).toHaveValue('/home/u/Müller');
    await fireEvent.click(screen.getByTestId('create-submit'));
    await settle();
    expect(fake.calls.at(-1)?.body).toEqual({ name: 'docs', path: '/home/u/Müller' });
    expect(location.hash).toBe('#/pool/p1/invite');
  });

  it('a cancelled dialog keeps the typed folder', async () => {
    fake.folder = null;
    render(CreatePool);
    await fireEvent.input(screen.getByTestId('create-folder'), { target: { value: '/typed' } });
    await fireEvent.click(screen.getByTestId('create-choose'));
    await settle();
    expect(screen.getByTestId('create-folder')).toHaveValue('/typed');
  });

  it('requires name and folder before calling the daemon', async () => {
    render(CreatePool);
    await fireEvent.click(screen.getByTestId('create-submit'));
    await settle();
    expect(screen.getAllByText('Required')).toHaveLength(2);
    expect(fake.calls).toHaveLength(0);
  });

  it('shows a path error at the folder field', async () => {
    fake.fail('POST', '/v1/pools', { kind: 'usage', message: 'path /home/u is inside pool docs', code: null });
    render(CreatePool);
    await fireEvent.input(screen.getByTestId('create-name'), { target: { value: 'x' } });
    await fireEvent.input(screen.getByTestId('create-folder'), { target: { value: '/home/u' } });
    await fireEvent.click(screen.getByTestId('create-submit'));
    await settle();
    expect(screen.getByTestId('create-folder')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText('path /home/u is inside pool docs')).toBeInTheDocument();
  });

  it('shows a name error at the name field', async () => {
    fake.fail('POST', '/v1/pools', { kind: 'conflict', message: 'a pool named "docs" already exists', code: null });
    render(CreatePool);
    await fireEvent.input(screen.getByTestId('create-name'), { target: { value: 'docs' } });
    await fireEvent.input(screen.getByTestId('create-folder'), { target: { value: '/home/u/d' } });
    await fireEvent.click(screen.getByTestId('create-submit'));
    await settle();
    expect(screen.getByTestId('create-name')).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByTestId('create-folder')).not.toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByText('a pool named "docs" already exists')).toBeInTheDocument();
  });

  describe('a folder with software projects', () => {
    const box = () => screen.queryByRole('checkbox', { name: 'This folder contains software projects' });
    async function create() {
      fake.on('POST', '/v1/pools', { pool: { id: 'p1', name: 'code' }, code: 'BLK1-X' });
      await fireEvent.input(screen.getByTestId('create-name'), { target: { value: 'code' } });
      await fireEvent.input(screen.getByTestId('create-folder'), { target: { value: '/home/u/code' } });
      await fireEvent.click(screen.getByTestId('create-submit'));
      await settle();
      return fake.calls.at(-1)?.body;
    }

    it('is off at first, says what it does, and is sent when it is ticked', async () => {
      connection.apiLevel = 7;
      render(CreatePool);
      expect(box()).not.toBeChecked();
      expect(box()).toHaveAccessibleDescription('Then folders named build, dist and target are not synced.');
      expect(await create()).toEqual({ name: 'code', path: '/home/u/code' });
      await fireEvent.click(box()!);
      expect(await create()).toEqual({ name: 'code', path: '/home/u/code', software: true });
    });

    it('in German', () => {
      setLanguage('de', '');
      connection.apiLevel = 7;
      render(CreatePool);
      expect(screen.getByRole('checkbox', { name: 'Dieser Ordner enthält Softwareprojekte' }))
        .toHaveAccessibleDescription('Dann werden Ordner namens build, dist und target nicht synchronisiert.');
    });

    it.each([6, null])('is not there with a daemon of API level %s, and not sent, also when it was ticked before', async (level) => {
      connection.apiLevel = 7;
      render(CreatePool);
      await fireEvent.click(box()!);
      connection.apiLevel = level;
      await settle();
      expect(box()).toBeNull();
      connection.apiLevel ??= 6; // without a level nothing can be sent
      await settle();
      expect(await create()).toStrictEqual({ name: 'code', path: '/home/u/code' });
    });
  });

  it('cannot submit while the daemon is down', () => {
    connection.state = 'down';
    render(CreatePool);
    expect(screen.getByTestId('create-submit')).toBeDisabled();
  });

  it('brings an error of the whole form into view, each time it appears', async () => {
    const seen: unknown[] = [];
    vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element, how) { seen.push([this.textContent, how]); });
    fake.fail('POST', '/v1/pools', { kind: 'internal', message: 'disk is full', code: null });
    render(CreatePool);
    await fireEvent.input(screen.getByTestId('create-name'), { target: { value: 'docs' } });
    await fireEvent.input(screen.getByTestId('create-folder'), { target: { value: '/home/u/d' } });
    for (let i = 1; i <= 2; i++) {
      await fireEvent.click(screen.getByTestId('create-submit'));
      await settle();
      expect(seen).toHaveLength(i);
      expect(seen.at(-1)).toEqual([expect.stringContaining('disk is full'), { block: 'nearest' }]);
    }
  });
});
