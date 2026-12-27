// Duration inputs: "90", "90s", "15m", "6h", "2d", "1w" <-> seconds.
const UNITS: [string, number][] = [['w', 604800], ['d', 86400], ['h', 3600], ['m', 60], ['s', 1]];
const MAX = 100 * 365 * 86400; // anything beyond 100 years is a typo

/** Seconds, or null for an empty or invalid text. */
export function parseDuration(s: string): number | null {
  const m = /^(\d+)([smhdw]?)$/.exec(s.trim());
  if (!m) return null;
  const mult = m[2] === '' ? 1 : UNITS.find(([u]) => u === m[2])![1];
  const n = Number(m[1]) * mult;
  return Number.isSafeInteger(n) && n <= MAX ? n : null;
}

/** The text for a field: the largest unit that divides exactly. */
export function durationInput(seconds: number): string {
  if (seconds === 0) return '0s';
  for (const [u, mult] of UNITS) if (seconds % mult === 0) return `${seconds / mult}${u}`;
  return `${seconds}s`;
}
