import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../test/fakeIpc';
import { setIpc } from '../lib/ipc';
import { setLanguage } from '../lib/i18n/index.svelte';
import { connection } from '../lib/stores/connection.svelte';
import JoinPool from './JoinPool.svelte';

let fake: FakeIpc;
beforeEach(() => {
  setLanguage('en', '');
  fake = new FakeIpc();
  setIpc(fake);
  connection.state = 'up';
  connection.apiLevel = 2;
  location.hash = '#/join';
});
afterEach(() => vi.restoreAllMocks());

describe('JoinPool', () => {
  it('joins with a pasted code (whitespace removed) and optional fields empty', async () => {
    fake.on('POST', '/v1/join', { id: 'p7', name: 'docs' });
    render(JoinPool);
    await fireEvent.input(screen.getByTestId('join-code'), { target: { value: 'BLK1-AB\nCD ' } });
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    expect(fake.calls.at(-1)?.body).toEqual({ code: 'BLK1-ABCD', path: '', name: '' });
    expect(location.hash).toBe('#/pool/p7');
  });

  it('rejects text that is no code without calling the daemon', async () => {
    render(JoinPool);
    await fireEvent.input(screen.getByTestId('join-code'), { target: { value: 'hello' } });
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    expect(screen.getByText('An invite code starts with BLK1-.')).toBeInTheDocument();
    expect(fake.calls).toHaveLength(0);
  });

  it('shows a daemon code error at the code field', async () => {
    fake.fail('POST', '/v1/join', { kind: 'usage', message: 'invalid invite code: checksum mismatch', code: null });
    render(JoinPool);
    await fireEvent.input(screen.getByTestId('join-code'), { target: { value: 'BLK1-XYZ' } });
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    expect(screen.getByTestId('join-code')).toHaveAttribute('aria-invalid', 'true');
  });

  it('passes folder and name when given', async () => {
    fake.on('POST', '/v1/join', { id: 'p7', name: 'docs' });
    fake.folder = '/data/docs';
    render(JoinPool);
    await fireEvent.input(screen.getByTestId('join-code'), { target: { value: 'BLK1-A' } });
    await fireEvent.click(screen.getByTestId('join-choose'));
    await settle();
    await fireEvent.input(screen.getByTestId('join-name'), { target: { value: 'Dokumente' } });
    await fireEvent.click(screen.getByTestId('join-submit'));
    await settle();
    expect(fake.calls.at(-1)?.body).toEqual({ code: 'BLK1-A', path: '/data/docs', name: 'Dokumente' });
  });

  it('brings an error of the whole form into view, each time it appears', async () => {
    const seen: unknown[] = [];
    vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(function (this: Element, how) { seen.push([this.textContent, how]); });
    fake.fail('POST', '/v1/join', { kind: 'internal', message: 'disk is full', code: null });
    render(JoinPool);
    await fireEvent.input(screen.getByTestId('join-code'), { target: { value: 'BLK1-A' } });
    for (let i = 1; i <= 2; i++) {
      await fireEvent.click(screen.getByTestId('join-submit'));
      await settle();
      expect(seen).toHaveLength(i);
      expect(seen.at(-1)).toEqual([expect.stringContaining('disk is full'), { block: 'nearest' }]);
    }
  });
});
