<script lang="ts">
  // A language version from the catalog (GET /languages) for one language, picked with the kit Combobox: typing
  // filters the versions, and a version typed in full counts as picked. `placeholder` says what an empty field
  // means ("Detect from the build files", "Any", "Pick a version"). When the language changes, a version it does not
  // have is cleared.
  import { Combobox } from '@webmcp-kit/ui';
  import { untrack } from 'svelte';
  import { loadLanguages, versionsOf } from './languages.svelte';

  let {
    id,
    describedby,
    invalid,
    language,
    value = $bindable(''),
    placeholder = 'Pick a version',
  }: {
    id: string;
    describedby?: string;
    /** The Field's aria-invalid value. */
    invalid?: 'true';
    language: string;
    value?: string;
    placeholder?: string;
  } = $props();

  void loadLanguages().catch(() => {});
  let query = $state(untrack(() => value));
  const versions = $derived(versionsOf(language));
  const options = $derived(versions.map((v) => ({ value: v, label: v })));

  // The text decides the value once the catalog is known: a listed version, or none.
  $effect(() => {
    const t = query.trim();
    if (versions.length === 0) return;
    const next = versions.includes(t) ? t : '';
    if (untrack(() => value) !== next) value = next;
  });

  // A value set from outside (e.g. cleared after a submit) shows in the field.
  $effect(() => {
    const v = value;
    const t = untrack(() => query.trim());
    if ((untrack(() => versions).includes(t) ? t : '') !== v) query = v;
  });

  let lastLanguage = untrack(() => language);
  $effect(() => {
    if (language === lastLanguage) return;
    lastLanguage = language;
    if (!versionsOf(language).includes(untrack(() => query.trim()))) query = '';
  });
</script>

<Combobox
  {id}
  {describedby}
  {invalid}
  {options}
  {placeholder}
  pageSize={50}
  emptyText="No such version in the catalog."
  bind:query
  onselect={(o) => (value = o?.value ?? '')}
/>
