<script lang="ts">
  // Libraries: every library the member may read, a filter, and New library (docs/gui-spec.md "Libraries").
  import { Badge, Button, Dialog, Empty, Field, PageHead, Skeleton, Status, Tag, href, toast } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import { catalog, loadLanguages, parserNote } from '../../atlas/languages.svelte';
  import { accessLabel, formError, languageLabel, problemText, type LibraryView, type Page } from './library';

  let props: PageProps = $props();
  $effect(() => void props);

  let libraries = $state<LibraryView[]>([]);
  let loaded = $state(false);
  let loadError = $state('');
  let filter = $state('');

  const shown = $derived.by(() => {
    const f = filter.trim().toLowerCase();
    if (!f) return libraries;
    return libraries.filter((l) => l.name.toLowerCase().includes(f) || l.owner.email.toLowerCase().includes(f));
  });

  async function load() {
    try {
      const page = await api.get<Page<LibraryView>>('/libraries');
      libraries = [...page.items].sort((a, b) => a.name.localeCompare(b.name));
    } catch (e) {
      loadError = problemText(e);
    } finally {
      loaded = true;
    }
  }
  void load();

  // New library
  const formId = $props.id();
  let creating = $state(false);
  let name = $state('');
  let language = $state('');
  let busy = $state(false);
  let error = $state({ field: '', text: '' });

  function openCreate() {
    name = '';
    language = catalog.items[0]?.id ?? '';
    error = { field: '', text: '' };
    creating = true;
    loadLanguages()
      .then((l) => (language = l.some((x) => x.id === language) ? language : (l[0]?.id ?? language)))
      .catch((e: unknown) => (error = { field: '', text: problemText(e) }));
  }

  async function create(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = { field: '', text: '' };
    try {
      const lib = await api.post<LibraryView>('/libraries', { name: name.trim(), language });
      creating = false;
      toast(`Library ${lib.name} created.`);
      window.location.hash = href('libraries', String(lib.id));
    } catch (err) {
      error = formError(err, ['name', 'language']);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet lead()}{libraries.length} {libraries.length === 1 ? 'library' : 'libraries'}{/snippet}
{#snippet actions()}<Button icon="plus" variant="primary" onclick={openCreate}>New library</Button>{/snippet}

{#if !loaded}
  <Skeleton kind="cards" count={3} label="Loading the libraries…" />
{:else if loadError}
  <PageHead title="Not available" />
  <Empty>
    {loadError}
    {#snippet action()}<Button icon="refresh-cw" onclick={() => window.location.reload()}>Try again</Button>{/snippet}
  </Empty>
{:else}
  <div class="page-body">
    <PageHead title="Libraries" {lead} {actions} />
    {#if libraries.length === 0}
      <Empty>
        No libraries yet. Create one, then index a release of it so agents can look it up.
        {#snippet action()}<Button icon="plus" onclick={openCreate}>New library</Button>{/snippet}
      </Empty>
    {:else}
      <form class="form-inline" role="search" onsubmit={(e) => e.preventDefault()}>
        <Field label="Filter" help="Name or owner email">
          {#snippet children(f)}
            <input class="input" type="search" id={f.id} aria-describedby={f.describedby} bind:value={filter} />
          {/snippet}
        </Field>
      </form>
      {#if shown.length === 0}
        <Empty>
          No library matches “{filter.trim()}”.
          {#snippet action()}<Button icon="x" onclick={() => (filter = '')}>Clear filter</Button>{/snippet}
        </Empty>
      {:else}
        <ul class="card-grid" aria-label="Libraries">
          {#each shown as l (l.id)}
            <li class="card">
              <div class="card-body">
                <a class="card-link" href={href('libraries', String(l.id))}>{l.name}</a>
                <span class="muted">{l.owner.email}</span>
                <div class="row">
                  <Tag icon="code" title="Language">{languageLabel(l.language)}</Tag>
                  <Badge icon={l.visibility === 'global' ? 'radio' : 'lock'} title="Visibility">{l.visibility}</Badge>
                  <Badge tone="accent" icon="key-round" title="Your access">{accessLabel(l.access)}</Badge>
                </div>
              </div>
              <div class="card-footer">
                {#if l.releases.length === 0}
                  <span class="muted">No releases yet</span>
                {:else}
                  {#each l.releases.slice(0, 4) as r (r.version)}<Tag icon="tag">{r.version}</Tag>{/each}
                  {#if l.releases.length > 4}<span class="muted">+{l.releases.length - 4} more</span>{/if}
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  </div>
{/if}

{#if creating}
  <Dialog open title="New library" size="sm" onclose={() => (creating = false)}>
    <form id={formId} class="stack" onsubmit={create}>
      <Field
        label="Name"
        help="Letters, digits, '.', '_' or '-'; unique across the service."
        error={error.field === 'name' ? error.text : ''}
      >
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            autocomplete="off"
            required
            bind:value={name}
          />
        {/snippet}
      </Field>
      <Field label="Language" error={error.field === 'language' ? error.text : ''}>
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
      <p class="muted">{parserNote}</p>
      <p class="muted">You become its owner; it starts private.</p>
      {#if error.text && !error.field}<Status>{error.text}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (creating = false)}>Cancel</Button>
      <Button icon="plus" variant="primary" type="submit" form={formId} disabled={busy}>Create</Button>
    {/snippet}
  </Dialog>
{/if}
