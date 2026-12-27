import { describe, expect, it } from 'vitest';
import { href, parse } from './router.svelte';

describe('router', () => {
  it('parses the stage-1 routes', () => {
    expect(parse('')).toEqual({ name: 'overview' });
    expect(parse('#/')).toEqual({ name: 'overview' });
    expect(parse('#/create')).toEqual({ name: 'create' });
    expect(parse('#/join')).toEqual({ name: 'join' });
    expect(parse('#/pool/abc')).toEqual({ name: 'pool', ref: 'abc' });
    expect(parse('#/pool/abc/invite')).toEqual({ name: 'invite', ref: 'abc' });
  });
  it('decodes refs with umlauts, spaces and slashes', () => {
    expect(parse('#/pool/M%C3%BCller%20%2F%20x')).toEqual({ name: 'pool', ref: 'M\u00fcller / x' });
    expect(href(`/pool/${encodeURIComponent('M\u00fcller')}`)).toBe('#/pool/M%C3%BCller');
    // a decomposed (NFD) name stays distinct
    expect(href(`/pool/${encodeURIComponent('Mu\u0308ller')}`)).toBe('#/pool/Mu%CC%88ller');
  });
  it('unknown and malformed paths are notfound', () => {
    expect(parse('#/nope')).toEqual({ name: 'notfound' });
    expect(parse('#/pool/%E0%A4%A')).toEqual({ name: 'notfound' });
  });
  it('parses /pool/<ref>/activity', () => {
    expect(parse('#/pool/M%C3%BCller/activity')).toEqual({ name: 'pool-activity', ref: 'Müller' });
  });

  it('parses /pool/<ref>/versions', () => {
    expect(parse('#/pool/M%C3%BCller/versions')).toEqual({ name: 'pool-versions', ref: 'Müller' });
  });

  it('parses /traffic', () => {
    expect(parse('#/traffic')).toEqual({ name: 'traffic' });
  });

  it('parses /pool/<ref>/settings', () => {
    expect(parse('#/pool/M%C3%BCller/settings')).toEqual({ name: 'pool-settings', ref: 'Müller' });
  });

  it('parses /backup and /notifications', () => {
    expect(parse('#/backup')).toEqual({ name: 'backup' });
    expect(parse('#/notifications')).toEqual({ name: 'notifications' });
    expect(parse('#/device')).toEqual({ name: 'device' });
    expect(parse('#/settings')).toEqual({ name: 'settings' });
  });
});
