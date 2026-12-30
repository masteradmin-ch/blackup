import { beforeEach, describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/svelte';
import { FakeIpc, settle } from '../../test/fakeIpc';
import { ApiError } from '../../lib/api';
import type { WatchSummary } from '../../lib/gen/model';
import { setLanguage } from '../../lib/i18n/index.svelte';
import { setIpc } from '../../lib/ipc';
import { connection, summary } from '../../lib/stores/connection.svelte';
import ErrorText from './ErrorText.svelte';

const sum = (over: Partial<WatchSummary> = {}): WatchSummary => ({
  overall: 'ok', pools: 1, syncing_pools: 0, conflicts: 0, conflict_files: 0, alarms_unacked: 0, problems: [], ...over,
});
const refused = () => new ApiError('conflict', 'syncing is paused on this device; resume it first', 'paused');
let fake: FakeIpc;
beforeEach(() => {
  fake = new FakeIpc();
  setIpc(fake);
  fake.on('POST', '/v1/resume', { paused: false });
  Object.assign(connection, { state: 'up', apiLevel: 5 });
  summary.value = sum({ overall: 'paused', paused: true });
});
const text = () => screen.getByRole('alert').textContent!.replace(/\s+/g, ' ').trim();
const resume = () => screen.queryByRole('button', { name: 'Resume' });

describe('ErrorText', () => {
  it('names the kind and the message, without a button', () => {
    render(ErrorText, { props: { error: new ApiError('conflict', 'name taken') } });
    expect(text()).toBe('Not possible right now name taken');
    expect(resume()).toBeNull();
  });

  it('shows what cannot be seen in the message, apart from the words around it', () => {
    render(ErrorText, { props: { error: new ApiError('conflict', 'open a\u202Egpj.exe: denied') } });
    expect(text()).toBe('Not possible right now open a<U+202E>gpj.exe: denied');
    expect(screen.getByRole('alert').querySelector('bdi')).toHaveTextContent('open a<U+202E>gpj.exe: denied');
  });

  it('refused while paused: says so and offers "Resume", then to try again', async () => {
    render(ErrorText, { props: { error: refused() } });
    expect(text()).toBe('Syncing is paused. This does not work while paused. Resume first, then try again. Resume');
    resume()!.focus();
    await fireEvent.click(resume()!);
    await settle();
    expect(fake.count('POST', '/v1/resume')).toBe(1);
    expect(text()).toBe('Syncing is no longer paused. Please try again.');
    expect(screen.getByRole('alert')).toHaveFocus(); // the button is gone, Tab goes on from here
  });

  it('follows a pause that ends elsewhere, and does not take the focus', async () => {
    render(ErrorText, { props: { error: refused() } });
    summary.value = sum({ overall: 'syncing', pause_change: 'starting' });
    await settle();
    expect(text()).toBe('Syncing is starting again. Try again in a moment.');
    summary.value = sum();
    await settle();
    expect(text()).toBe('Syncing is no longer paused. Please try again.');
    expect(document.body).toHaveFocus();
    summary.value = sum({ overall: 'paused', paused: true });
    await settle();
    expect(resume()).toBeInTheDocument();
  });

  it('the refusal may be faster than the watch: it counts', () => {
    summary.value = sum();
    render(ErrorText, { props: { error: refused() } });
    expect(resume()).toBeInTheDocument();
  });

  it('a resume that fails says why and can be tried again', async () => {
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    render(ErrorText, { props: { error: refused() } });
    await fireEvent.click(resume()!);
    await settle();
    expect(text()).toContain('Syncing could not be resumed: disk full');
    expect(resume()).toBeInTheDocument();
  });

  it('why a resume failed stays when the page asks again by itself, until another error or try', async () => {
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    const r = render(ErrorText, { props: { error: refused() } });
    await fireEvent.click(resume()!);
    await settle();
    await r.rerender({ error: refused() });
    expect(text()).toContain('disk full');
    fake.on('POST', '/v1/resume', () => new Promise(() => {}));
    await fireEvent.click(resume()!);
    expect(text()).not.toContain('disk full');
  });

  it('why a resume failed is gone with another error', async () => {
    fake.fail('POST', '/v1/resume', { kind: 'internal', message: 'disk full', code: null });
    const r = render(ErrorText, { props: { error: refused() } });
    await fireEvent.click(resume()!);
    await settle();
    await r.rerender({ error: new ApiError('conflict', 'name taken') });
    expect(text()).toBe('Not possible right now name taken');
  });

  it('a new refusal starts over', async () => {
    const r = render(ErrorText, { props: { error: refused() } });
    await fireEvent.click(resume()!);
    await settle();
    summary.value = sum({ overall: 'paused', paused: true });
    await r.rerender({ error: refused() });
    expect(resume()).toBeInTheDocument();
  });

  it('after the pause, while Syncthing is not back: plain words, the reason only if there is one', async () => {
    // the words of the daemon's message do not matter, only what the watch says
    summary.value = sum({ overall: 'syncing', pause_change: 'starting' });
    render(ErrorText, { props: { error: new ApiError('conflict', 'any words', 'syncthing_not_ready') } });
    expect(text()).toBe('Syncing is starting again. Try again in a moment.');
    summary.value = sum({ overall: 'problem', pause_change: 'failed', pause_error: 'exit status 1' });
    await settle();
    expect(text()).toBe('Syncing did not start again after the pause. blackup keeps trying. If it stays like this, restart the device. Reason: exit status 1');
  });

  it('speaks German', () => {
    setLanguage('de', '');
    render(ErrorText, { props: { error: refused() } });
    expect(text()).toBe('Die Synchronisation ist pausiert. Das geht während der Pause nicht. Setze zuerst fort und versuche es dann noch einmal. Fortsetzen');
  });
});
