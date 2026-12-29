<script lang="ts">
  import type { Snippet } from 'svelte';

  let {
    id,
    label,
    value = $bindable(''),
    error = '',
    hint = '',
    multiline = false,
    readonly = false,
    disabled = false,
    mono = false,
    type = 'text',
    placeholder,
    testid,
    children,
  }: {
    id: string;
    label: string;
    value?: string | number;
    type?: 'text' | 'number' | 'password';
    placeholder?: string;
    error?: string;
    hint?: string;
    multiline?: boolean;
    readonly?: boolean;
    disabled?: boolean;
    mono?: boolean;
    testid?: string;
    children?: Snippet;
  } = $props();

  const describedBy = $derived(error ? `${id}-err` : hint ? `${id}-hint` : undefined);
</script>

<div class="field" class:invalid={!!error}>
  <label for={id}>{label}</label>
  <div class="field-row">
    {#if multiline}
      <textarea {id} {placeholder} class:mono bind:value {readonly} {disabled}rows="3" aria-invalid={!!error} aria-describedby={describedBy} data-testid={testid}></textarea>
    {:else}
      <input {id} {type} {placeholder} class:mono bind:value {readonly} {disabled}aria-invalid={!!error} aria-describedby={describedBy} data-testid={testid} />
    {/if}
    {@render children?.()}
  </div>
  {#if error}
    <p class="error" id="{id}-err" role="alert">{error}</p>
  {:else if hint}
    <p class="hint" id="{id}-hint">{hint}</p>
  {/if}
</div>
