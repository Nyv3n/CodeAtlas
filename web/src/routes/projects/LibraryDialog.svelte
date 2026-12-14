<script lang="ts">
  // Add a library to a project, or change one: the alias and the release, picked from the library's releases or
  // "newest fitting". Adding offers the libraries the owner can read that are not yet in the project.
  import { Button, Dialog, Field, Status } from '@webmcp-kit/ui';
  import { languageLabel } from '../../atlas/languages.svelte';
  import { api } from '../../lib/session';
  import {
    all,
    problemField,
    problemText,
    type LibrarySummary,
    type Project,
    type ProjectLibrary,
    type Release,
  } from './project';

  interface Props {
    project: Project;
    /** The library to change; null to add one. */
    library: ProjectLibrary | null;
    onclose: () => void;
    onsaved: (p: Project, message: string) => void;
  }
  let { project, library, onclose, onsaved }: Props = $props();

  // The form starts from the library as it was when the dialog opened.
  const start = (() => library)();
  const adding = start === null;
  const startID = start?.library_id !== undefined ? String(start.library_id) : '';
  let choices = $state<LibrarySummary[] | null>(null);
  let chosen = $state(startID);
  let alias = $state(start?.alias ?? '');
  let pinned = $state(start?.pinned_version ?? '');
  let releases = $state<Release[] | null>(null);
  let loadError = $state('');
  let formError = $state('');
  let field = $state('');
  let busy = $state(false);

  const chosenName = $derived(
    adding ? (choices?.find((c) => String(c.id) === chosen)?.name ?? '') : (library?.name ?? library?.alias ?? ''),
  );

  async function loadChoices() {
    try {
      const inProject = new Set(project.libraries.map((l) => l.library_id));
      const libs = await all<LibrarySummary>((p) => api.get(p), '/libraries');
      // A project uses only libraries of its own language (the server refuses the others too).
      choices = libs.filter((l) => !inProject.has(l.id) && l.language === project.language);
    } catch (e) {
      loadError = problemText(e);
    }
  }

  let asked = '';
  async function loadReleases(id: string) {
    asked = id;
    releases = null;
    if (!id) return;
    try {
      const rs = await all<Release>((p) => api.get(p), `/libraries/${encodeURIComponent(id)}/releases`);
      // The answer is oldest first; newest first is easier to pick from.
      if (asked === id) releases = rs.filter((r) => r.status === 'ready').reverse();
    } catch (e) {
      if (asked === id) loadError = problemText(e);
    }
  }

  if (adding) void loadChoices();
  else void loadReleases(startID);

  function pick(id: string) {
    chosen = id;
    pinned = '';
    loadError = '';
    void loadReleases(id);
  }

  async function save(e?: SubmitEvent) {
    e?.preventDefault();
    if (!chosen) {
      field = 'library';
      formError = 'Pick a library.';
      return;
    }
    busy = true;
    formError = '';
    field = '';
    try {
      const p = await api.put<Project>(`/projects/${project.id}/libraries/${encodeURIComponent(chosen)}`, {
        alias: alias.trim(),
        pinned_version: pinned,
      });
      onsaved(p, adding ? `${chosenName} was added to the project.` : 'Saved.');
    } catch (err) {
      formError = problemText(err);
      field = problemField(err);
    } finally {
      busy = false;
    }
  }

  const fields = ['library', 'alias', 'pinned_version'];
</script>

<Dialog open title={adding ? 'Add a library' : `Change ${library?.alias ?? ''}`} {onclose}>
  <form id="library-form" class="stack" onsubmit={save}>
    {#if adding}
      <Field
        label="Library"
        help="{languageLabel(
          project.language,
        )} libraries you can read that are not yet in this project: only {languageLabel(
          project.language,
        )} libraries can be added to a {languageLabel(project.language)} project."
        error={field === 'library' ? formError : undefined}
      >
        {#snippet children(f)}
          <select
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            value={chosen}
            disabled={choices === null}
            onchange={(ev) => pick(ev.currentTarget.value)}
          >
            <option value="">
              {choices === null ? 'Loading…' : choices.length === 0 ? 'No other library to add' : 'Choose a library'}
            </option>
            {#each choices ?? [] as c (c.id)}<option value={String(c.id)}>{c.name}</option>{/each}
          </select>
        {/snippet}
      </Field>
    {:else}
      <p>Library: <strong>{library?.name}</strong></p>
    {/if}
    <Field
      label="Alias (optional)"
      help="The library's name inside the project; empty keeps the library's own name."
      error={field === 'alias' ? formError : undefined}
    >
      {#snippet children(f)}
        <input
          class="input"
          id={f.id}
          aria-describedby={f.describedby}
          aria-invalid={f.invalid}
          autocomplete="off"
          bind:value={alias}
        />
      {/snippet}
    </Field>
    <Field
      label="Release"
      help="Newest fitting follows new releases that fit the project's language version."
      error={field === 'pinned_version' ? formError : undefined}
    >
      {#snippet children(f)}
        <select
          class="input"
          id={f.id}
          aria-describedby={f.describedby}
          aria-invalid={f.invalid}
          bind:value={pinned}
          disabled={!chosen}
        >
          <option value="">Newest fitting release</option>
          {#each releases ?? [] as r (r.version)}<option value={r.version}>{r.version}</option>{/each}
        </select>
      {/snippet}
    </Field>
    {#if loadError}<Status>{loadError}</Status>{/if}
    {#if formError && !fields.includes(field)}<Status>{formError}</Status>{/if}
  </form>
  {#snippet actions()}
    <Button icon="x" onclick={onclose}>Cancel</Button>
    {#if adding}
      <Button icon="plus" variant="primary" type="submit" form="library-form" disabled={busy}>Add</Button>
    {:else}
      <Button icon="check" variant="primary" type="submit" form="library-form" disabled={busy}>Save</Button>
    {/if}
  {/snippet}
</Dialog>
