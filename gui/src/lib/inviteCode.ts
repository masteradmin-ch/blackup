/** internal/invite.Prefix */
export const CODE_PREFIX = 'BLK1-';

/** Codes pasted from mail or chat often carry line breaks or spaces. */
export function normalizeCode(s: string): string {
  return s.replace(/\s+/g, '');
}

export function looksLikeCode(s: string): boolean {
  return s.startsWith(CODE_PREFIX) && s.length > CODE_PREFIX.length;
}
