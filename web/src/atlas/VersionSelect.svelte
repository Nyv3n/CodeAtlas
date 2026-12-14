<script lang="ts">
  // A language version picked from the catalog (GET /languages) for one language. `empty` names the choice that
  // sends no version ("Detect from the build files", "Any"); without it a version must be picked.
  import { loadLanguages, versionsOf } from './languages.svelte';

  let {
    id,
    describedby,
    invalid,
    language,
    value = $bindable(''),
    empty,
    placeholder = 'Pick a version',
  }: {
    id: string;
    describedby?: string;
    /** The Field's aria-invalid value. */
    invalid?: 'true' | boolean;
    language: string;
    value?: string;
    empty?: string;
    placeholder?: string;
  } = $props();

  void loadLanguages().catch(() => {});
  const versions = $derived(versionsOf(language));
  // A version the catalog does not list for this language (another language was chosen) is dropped.
  $effect(() => {
    if (value && versions.length && !versions.includes(value)) value = '';
  });
</script>

<select class="input input-narrow" {id} aria-describedby={describedby} aria-invalid={invalid} bind:value>
  {#if empty !== undefined}<option value="">{empty}</option>{:else}<option value="" disabled>{placeholder}</option>{/if}
  {#each versions as v (v)}<option value={v}>{v}</option>{/each}
</select>
