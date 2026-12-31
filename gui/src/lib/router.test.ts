import { afterEach, describe, expect, it } from 'vitest';
import { href, navigate, parse, route, versionsPath, type Route } from './router.svelte';

describe('router', () => {
  it.each<[string, Route]>([
    ['', { name: 'overview' }],
    ['#/', { name: 'overview' }],
    ['#/add', { name: 'add' }],
    ['#/create', { name: 'add', way: 'create' }],
    ['#/join', { name: 'add', way: 'join' }],
    ['#/pool/abc', { name: 'pool', ref: 'abc', tab: 'devices' }],
    ['#/pool/abc/conflicts', { name: 'pool', ref: 'abc', tab: 'conflicts' }],
    ['#/pool/abc/activity', { name: 'pool', ref: 'abc', tab: 'activity' }],
    ['#/pool/abc/activity/changes', { name: 'pool', ref: 'abc', tab: 'activity', part: 'changes' }],
    ['#/pool/abc/activity/events', { name: 'pool', ref: 'abc', tab: 'activity', part: 'events' }],
    ['#/pool/abc/versions', { name: 'pool', ref: 'abc', tab: 'versions' }],
    ['#/pool/abc/settings', { name: 'pool', ref: 'abc', tab: 'settings' }],
    ['#/pool/abc/invite', { name: 'invite', ref: 'abc' }],
    ['#/backup', { name: 'hub' }],
    ['#/notifications', { name: 'messages', tab: 'now' }],
    ['#/notifications/earlier', { name: 'messages', tab: 'earlier' }],
    ['#/notifications/channels', { name: 'messages', tab: 'channels' }],
    ['#/device', { name: 'settings', section: 'device' }],
    ['#/traffic', { name: 'settings', section: 'traffic' }],
    ['#/updates', { name: 'settings', section: 'updates' }],
    ['#/settings', { name: 'settings' }],
  ])('%s', (hash, route) => {
    expect(parse(hash)).toStrictEqual(route);
  });

  it('decodes refs with umlauts, spaces and slashes', () => {
    expect(parse('#/pool/M%C3%BCller%20%2F%20x')).toEqual({ name: 'pool', ref: 'M\u00fcller / x', tab: 'devices' });
    expect(parse('#/pool/M%C3%BCller%20%2F%20x/versions')).toEqual({ name: 'pool', ref: 'M\u00fcller / x', tab: 'versions' });
    expect(href(`/pool/${encodeURIComponent('M\u00fcller')}`)).toBe('#/pool/M%C3%BCller');
    // a decomposed (NFD) name stays distinct
    expect(href(`/pool/${encodeURIComponent('Mu\u0308ller')}`)).toBe('#/pool/Mu%CC%88ller');
  });

  it('a pool may be named like a page', () => {
    expect(parse('#/pool/settings')).toEqual({ name: 'pool', ref: 'settings', tab: 'devices' });
    expect(parse('#/pool/settings/settings')).toEqual({ name: 'pool', ref: 'settings', tab: 'settings' });
    expect(parse('#/pool/invite/invite')).toEqual({ name: 'invite', ref: 'invite' });
  });

  it.each([
    '#/nope', '#/pool', '#/pool/abc/nope', '#/pool/abc/constructor', '#/pool/abc/settings/x', '#/pool/abc/versions/stats', '#/pool/abc/activity/nope', '#/pool/abc/activity/stats/x', '#/settings/x',
    '#/pool/abc/versions?', '#/pool/abc/versions?x=1', '#/pool/abc/versions?path=%', '#/pool/abc/settings?path=a', '#/pool/abc?path=a', '#/?path=a', '#/constructor', '#/notifications/now', '#/notifications/constructor', '#/notifications/earlier/x',
    '#/pool/%E0%A4%A', '#/pool/abc/%', '#/%',
  ])('unknown or malformed: %s', (hash) => {
    expect(parse(hash)).toEqual({ name: 'notfound' });
  });

  it.each([
    'a.txt', 'Bills/2026/internet.pdf', 'M\u00fcller/\u00c4rzte liste.txt', 'Mu\u0308ller.txt', 'a b  c', '#1/what?.txt', '100%.txt', '%41', 'a&path=b', 'a+b=c', "it's (1)!*~", '"<q>`', 'x\u202egpj.exe',
    '\ud83d\udc68\u200d\ud83d\udc69.jpg', 'line\nbreak', 'back\\slash', 'versions', '..',
  ])('a file of the earlier versions: %j', async (path) => {
    expect(parse(href(versionsPath('M\u00fcller / x?', path)))).toStrictEqual({ name: 'pool', ref: 'M\u00fcller / x?', tab: 'versions', path });
    // also through the address of a page
    const link = document.createElement('a');
    link.href = href(versionsPath('p1', path));
    expect(parse(link.hash)).toStrictEqual({ name: 'pool', ref: 'p1', tab: 'versions', path });
  });

  it('without a file it is the tab', () => {
    expect(versionsPath('p1')).toBe('/pool/p1/versions');
  });
});

describe('a link to a file', () => {
  const heard = () => new Promise((res) => window.addEventListener('hashchange', res, { once: true }));
  const go = async (path: string) => {
    const news = heard();
    navigate(path);
    await news;
  };
  afterEach(() => { location.hash = '#/'; });

  it('works again while its tab is open, and not on its own', async () => {
    const link = versionsPath('p1', 'Bills/a b.ods');
    await go(link);
    expect(route.current).toMatchObject({ tab: 'versions', path: 'Bills/a b.ods' });
    expect(location.hash).toBe('#/pool/p1/versions'); // the person goes on from there
    const { visits } = route;
    await go(link);
    expect(route.current).toMatchObject({ path: 'Bills/a b.ods' });
    expect(route.visits).toBe(visits + 1);
    await go('/pool/p1/conflicts');
    expect(route.visits).toBe(visits + 1);
    await go('/pool/p1/versions');
    expect(route.current).toStrictEqual({ name: 'pool', ref: 'p1', tab: 'versions' });
  });
});
