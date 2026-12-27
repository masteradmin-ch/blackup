import { describe, it, expect } from 'vitest';
import { parseDuration, durationInput } from './duration';

describe('parseDuration', () => {
  it.each([
    ['90', 90], ['90s', 90], ['15m', 900], ['6h', 21600], ['2d', 172800], ['1w', 604800], [' 1h ', 3600], ['0', 0],
  ])('%s -> %d', (s, n) => expect(parseDuration(s)).toBe(n));
  it.each(['', 'h', '1.5h', '-1h', '1y', '10 h', '9999999999999d'])('rejects %s', (s) => expect(parseDuration(s)).toBeNull());
});

describe('durationInput', () => {
  it.each([[0, '0s'], [90, '90s'], [3600, '1h'], [5400, '90m'], [172800, '2d'], [604800, '1w'], [86401, '86401s']])(
    '%d -> %s', (n, s) => expect(durationInput(n)).toBe(s));
  it('round-trips', () => {
    for (const n of [1, 60, 61, 3600, 86400, 1209600]) expect(parseDuration(durationInput(n))).toBe(n);
  });
});
