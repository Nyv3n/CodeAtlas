<script lang="ts">
  // A language from the catalog (GET /languages), picked with the kit Combobox; a name typed in full (any case)
  // counts as picked. New languages arrive with their parser in an update of CodeAtlas, never through a form.
  import { Combobox } from '@webmcp-kit/ui';
  import { untrack } from 'svelte';
  import { catalog, loadLanguages } from './languages.svelte';

  let {
    id,
    describedby,
    invalid,
    value = $bindable(''),
  }: {
    id: string;
    describedby?: string;
    /** The Field's aria-invalid value. */
    invalid?: 'true';
    value?: string;
  } = $props();

  void loadLanguages().catch(() => {});
  const options = $derived(catalog.items.map((l) => ({ value: l.id, label: l.name })));
  let query = $state('');

  // Show the name of the language set from outside once the catalog is known.
  let shown = false;
  $effect(() => {
    if (shown || options.length === 0) return;
    shown = true;
    const v = untrack(() => value);
    query = options.find((o) => o.value === v)?.label ?? '';
  });

  // A value set from outside shows its name.
  $effect(() => {
    const v = value;
    if (!shown) return;
    const t = untrack(() => query.trim().toLowerCase());
    const implied = untrack(() => options).find((o) => o.label.toLowerCase() === t || o.value === t)?.value ?? '';
    if (implied !== v) query = untrack(() => options).find((o) => o.value === v)?.label ?? '';
  });

  // A name typed in full picks the language; anything else picks none.
  $effect(() => {
    const t = query.trim().toLowerCase();
    if (options.length === 0) return;
    const next = options.find((o) => o.label.toLowerCase() === t || o.value === t)?.value ?? '';
    if (untrack(() => value) !== next) value = next;
  });
</script>

<Combobox
  {id}
  {describedby}
  {invalid}
  {options}
  placeholder="Pick a language"
  emptyText="CodeAtlas has no parser for this language."
  bind:query
  onselect={(o) => (value = o?.value ?? '')}
/>
