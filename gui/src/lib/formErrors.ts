import type { ApiError } from './api';

export type FormErrors<F extends string> = Partial<Record<F, string>> & { form?: ApiError };

const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/** Refused because of a pause, during it or until syncing is back: ErrorText says what to do. */
export function isRefusal(err: ApiError): boolean {
  return err.code === 'paused' || err.code === 'syncthing_not_ready';
}

/**
 * The daemon reports input errors as text. A usage or conflict error whose
 * text names a field (whole word) is shown at that field, everything else
 * above the form. So is a refusal because of the pause, whatever words its reason has.
 */
export function placeError<F extends string>(err: ApiError, fields: Record<F, string[]>): FormErrors<F> {
  if (!isRefusal(err) && (err.kind === 'usage' || err.kind === 'conflict')) {
    for (const [field, words] of Object.entries(fields) as [F, string[]][]) {
      if (words.some((w) => new RegExp(`\\b${escapeRegExp(w)}\\b`, 'i').test(err.message))) {
        return { [field]: err.message } as FormErrors<F>;
      }
    }
  }
  return { form: err } as FormErrors<F>;
}
