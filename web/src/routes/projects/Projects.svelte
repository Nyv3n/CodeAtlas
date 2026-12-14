<script lang="ts">
  // Projects: the member's own projects and those shared with them; New project creates one and lands on it.
  import { Button, Dialog, Empty, Field, PageHead, Skeleton, Status, Tag, href, toast } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import VersionSelect from '../../atlas/VersionSelect.svelte';
  import { catalog, loadLanguages, parserNote } from '../../atlas/languages.svelte';
  import { all, languageLabel, problemField, problemText, type Project } from './project';

  let props: PageProps = $props();
  $effect(() => void props);

  let projects = $state<Project[] | null>(null);
  let error = $state('');

  async function load() {
    try {
      projects = await all<Project>((p) => api.get(p), '/projects');
    } catch (e) {
      error = problemText(e);
    }
  }
  void load();

  let creating = $state(false);
  let name = $state('');
  let language = $state('');
  let version = $state('');
  let formError = $state('');
  let field = $state('');
  let busy = $state(false);

  function openNew() {
    name = '';
    language = catalog.items[0]?.id ?? '';
    version = '';
    formError = '';
    field = '';
    creating = true;
    loadLanguages()
      .then((l) => (language ||= l[0]?.id ?? ''))
      .catch((e: unknown) => (formError = problemText(e)));
  }

  async function create(e?: SubmitEvent) {
    e?.preventDefault();
    if (!version) {
      field = 'language_version';
      formError = 'Pick a language version: releases built for it or an older one are used.';
      return;
    }
    busy = true;
    formError = '';
    field = '';
    try {
      const p = await api.post<Project>('/projects', { name: name.trim(), language, language_version: version });
      creating = false;
      toast(`Project ${p.name} was created.`);
      window.location.hash = href('projects', String(p.id));
    } catch (err) {
      formError = problemText(err);
      field = problemField(err);
    } finally {
      busy = false;
    }
  }
</script>

<PageHead title="Projects">
  {#snippet lead()}A project is the set of libraries one agent connection may search.{/snippet}
  {#snippet actions()}<Button icon="plus" variant="primary" onclick={openNew}>New project</Button>{/snippet}
</PageHead>

<div class="page-body stack">
  {#if error}
    <Status>{error}</Status>
  {:else if projects === null}
    <Skeleton kind="rows" count={4} label="Loading projects…" />
  {:else if projects.length === 0}
    <Empty>
      You have no projects yet, and none is shared with you. Create one to give an agent a set of libraries to search.
      {#snippet action()}<Button icon="plus" variant="primary" onclick={openNew}>New project</Button>{/snippet}
    </Empty>
  {:else}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">Your projects and projects shared with you</caption>
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Language</th>
            <th scope="col">Libraries</th>
            <th scope="col">Owner</th>
          </tr>
        </thead>
        <tbody>
          {#each projects as p (p.id)}
            <tr>
              <td data-label="Name"><a href={href('projects', String(p.id))}><strong>{p.name}</strong></a></td>
              <td data-label="Language">{languageLabel(p.language, p.language_version)}</td>
              <td data-label="Libraries">
                {#if p.libraries.length === 0}
                  <span class="muted">none</span>
                {:else}
                  <span class="chips">
                    {#each p.libraries as l (l.alias)}<Tag>{l.alias}</Tag>{/each}
                  </span>
                {/if}
              </td>
              <td data-label="Owner">
                {p.owner.name}
                {#if p.mine}<Tag>you</Tag>{:else}<span class="muted">(shared with you)</span>{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if creating}
  <Dialog open title="New project" size="sm" onclose={() => (creating = false)}>
    <form id="new-project" class="stack" onsubmit={create}>
      <Field
        label="Name"
        help="1 to 80 characters, for example My App."
        error={field === 'name' ? formError : undefined}
      >
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            autocomplete="off"
            bind:value={name}
          />
        {/snippet}
      </Field>
      <Field label="Language" error={field === 'language' ? formError : undefined}>
        {#snippet children(f)}
          <select
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={language}
          >
            {#each catalog.items as l (l.id)}<option value={l.id}>{l.name}</option>{/each}
          </select>
        {/snippet}
      </Field>
      <Field
        label="Language version"
        help="Releases built for this version or an older one are used; newer ones are not."
        error={field === 'language_version' ? formError : undefined}
      >
        {#snippet children(f)}
          <VersionSelect id={f.id} describedby={f.describedby} invalid={f.invalid} {language} bind:value={version} />
        {/snippet}
      </Field>
      <p class="muted">{parserNote}</p>
      {#if formError && !['name', 'language', 'language_version'].includes(field)}<Status>{formError}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (creating = false)}>Cancel</Button>
      <Button icon="plus" variant="primary" type="submit" form="new-project" disabled={busy}>Create</Button>
    {/snippet}
  </Dialog>
{/if}
