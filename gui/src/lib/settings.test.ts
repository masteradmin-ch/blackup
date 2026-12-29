import { beforeEach, expect, it } from 'vitest';
import { FakeIpc } from '../test/fakeIpc';
import { setIpc } from './ipc';
import { changeSettings, pickIcon } from './settings';

let fake: FakeIpc;
beforeEach(() => {
  fake = new FakeIpc();
  setIpc(fake);
});

it('two changes at the same time both last', async () => {
  const [a, b] = await Promise.all([changeSettings({ theme: 'dark' }), pickIcon('D1', 'server', [])]);
  expect(a.theme).toBe('dark');
  expect(b).toEqual(fake.settings);
  expect(fake.settings).toMatchObject({ theme: 'dark', device_icons: { D1: 'server' }, language: 'system' });
});

it('a change that fails says so and does not hold up the next one', async () => {
  const save = fake.setSettings;
  fake.setSettings = async () => { throw { kind: 'internal', message: 'disk full', code: null }; };
  await expect(changeSettings({ theme: 'dark' })).rejects.toMatchObject({ message: 'disk full' });
  fake.setSettings = save;
  await changeSettings({ language: 'de' });
  expect(fake.settings).toMatchObject({ theme: 'system', language: 'de' });
});

it('makes room for a new icon among devices that are gone', async () => {
  fake.settings.device_icons = Object.fromEntries(Array.from({ length: 200 }, (_, i) => [`A${i}`, 'server' as const]));
  await pickIcon('Z', 'laptop', ['A7', 'Z']);
  expect(fake.settings.device_icons).toEqual({ A7: 'server', Z: 'laptop' });
});
