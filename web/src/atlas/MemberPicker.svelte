<script lang="ts">
  // Finds a member by part of a name or an email while typing (GET /members?q=, from two characters) with the kit
  // Combobox, for granting, sharing and handing over. Allow-listed people who have not signed in yet are listed but
  // cannot be chosen: picking one says so and leaves `chosen` empty.
  import { Combobox, Field, type ComboboxSearch } from '@webmcp-kit/ui';
  import { findMembers, notSignedInYet, pickable, type Candidate, type Member } from './members';

  let {
    label,
    help = 'Part of a name or an email address.',
    exclude = [],
    chosen = $bindable(null),
    error = '',
  }: {
    label: string;
    help?: string;
    /** Members that are not offered (e.g. the current owner). */
    exclude?: number[];
    /** The member picked, null while none (or someone who cannot be picked yet) is. */
    chosen?: Member | null;
    /** An error of the action that uses the pick, shown under the field. */
    error?: string;
  } = $props();

  let query = $state('');
  let note = $state('');
  const found = new Map<string, Candidate>();

  const keyOf = (c: Candidate) => (c.id === null ? `email:${c.email}` : String(c.id));

  const search: ComboboxSearch = async (q) => {
    if (q.trim().length < 2) return { items: [], next_cursor: null };
    const people = (await findMembers(q.trim())).filter((c) => c.id === null || !exclude.includes(c.id));
    for (const c of people) found.set(keyOf(c), c);
    return {
      items: people.map((c) => ({
        value: keyOf(c),
        label: c.name || c.email,
        detail: pickable(c) ? c.email : `${c.email} · not signed in yet`,
      })),
      next_cursor: null,
    };
  };

  const emptyText = $derived(
    query.trim().length < 2
      ? 'Type at least two characters of a name or email.'
      : `No member found for “${query.trim()}”. Try part of the name or the email address.`,
  );
</script>

<Field {label} {help} error={note || error}>
  {#snippet children(f)}
    <Combobox
      id={f.id}
      describedby={f.describedby}
      invalid={f.invalid}
      {search}
      {emptyText}
      bind:query
      onselect={(o) => {
        const c = o ? found.get(o.value) : undefined;
        chosen = c && pickable(c) ? c : null;
        note = c && !pickable(c) ? `${c.email}: ${notSignedInYet}` : '';
      }}
    />
  {/snippet}
</Field>
