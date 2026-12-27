import { createRawSnippet } from 'svelte';

export function text(s: string) {
  return createRawSnippet(() => ({ render: () => `<span>${s}</span>` }));
}
