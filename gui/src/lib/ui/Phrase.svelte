<!-- A sentence with names or paths in it, each isolated: a right-to-left one must not reorder the words around it. -->
<script lang="ts">
  /** text builds the sentence, with mark() around each name: (mark) => t('…', { path: mark(path) }) */
  let { text }: { text: (mark: (name: string) => string) => string } = $props();

  const parts = $derived.by(() => {
    const names: string[] = [];
    // only the place goes into the sentence, so nothing in a name can end its isolation
    const sentence = text((name) => `\0${names.push(name) - 1}\0`);
    return sentence.split('\0').map((part, i) => (i % 2 ? { name: names[Number(part)] } : { part }));
  });
</script>

{#each parts as p, i (i)}{#if p.name !== undefined}<bdi>{p.name}</bdi>{:else}{p.part}{/if}{/each}
