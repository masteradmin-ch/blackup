import { describe, expect, it } from 'vitest';
import { ApiError } from './api';
import { placeError } from './formErrors';
import { looksLikeCode, normalizeCode } from './inviteCode';

const fields = { name: ['name', 'named'], folder: ['path', 'folder', 'directory'] };

describe('placeError', () => {
  it('puts a usage error at the field its message names', () => {
    expect(placeError(new ApiError('usage', 'path /x is inside pool docs'), fields)).toEqual({ folder: 'path /x is inside pool docs' });
    expect(placeError(new ApiError('conflict', 'a pool named "docs" exists'), fields)).toEqual({ name: 'a pool named "docs" exists' });
  });
  it('keeps everything else at form level', () => {
    const e = new ApiError('internal', 'syncthing failed');
    expect(placeError(e, fields)).toEqual({ form: e });
    const u = new ApiError('usage', 'something odd');
    expect(placeError(u, fields)).toEqual({ form: u });
  });
  it('a refusal because of the pause belongs to no field, whatever its reason names', () => {
    for (const code of ['paused', 'syncthing_not_ready']) {
      const e = new ApiError('conflict', 'Syncthing does not start: no such directory', code);
      expect(placeError(e, fields)).toEqual({ form: e });
    }
  });
  it('treats regex characters in the field words literally', () => {
    const e = new ApiError('usage', 'bad value in item');
    expect(placeError(e, { f: ['.*', 'it(em'] })).toEqual({ form: e });
    expect(placeError(new ApiError('usage', 'see a.b here'), { f: ['a.b'] })).toEqual({ f: 'see a.b here' });
  });
  it('matches whole words only', () => {
    const e = new ApiError('usage', 'renamed device');
    expect(placeError(e, fields)).toEqual({ form: e });
  });
});

describe('invite code', () => {
  it('removes all whitespace from pasted codes', () => {
    expect(normalizeCode('  BLK1-AB\nCD \t EF ')).toBe('BLK1-ABCDEF');
  });
  it('recognizes the prefix', () => {
    expect(looksLikeCode('BLK1-ABC')).toBe(true);
    expect(looksLikeCode('blk1-abc')).toBe(false);
    expect(looksLikeCode('')).toBe(false);
  });
});
