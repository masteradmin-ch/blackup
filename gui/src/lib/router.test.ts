import { describe, expect, it } from 'vitest';
import { href, parse, type Route } from './router.svelte';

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
    '#/nope', '#/pool', '#/pool/abc/nope', '#/pool/abc/constructor', '#/pool/abc/settings/x', '#/pool/abc/versions/stats', '#/pool/abc/activity/nope', '#/pool/abc/activity/stats/x', '#/settings/x', '#/constructor', '#/notifications/now', '#/notifications/constructor', '#/notifications/earlier/x',
    '#/pool/%E0%A4%A', '#/pool/abc/%', '#/%',
  ])('unknown or malformed: %s', (hash) => {
    expect(parse(hash)).toEqual({ name: 'notfound' });
  });
});
