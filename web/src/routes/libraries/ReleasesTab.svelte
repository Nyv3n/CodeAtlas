<script lang="ts">
  // Tab Releases: the indexed releases; maintainers correct a language version or delete a release.
  import { Button, Dialog, Empty, Field, Time, confirmAction, href, hrefQuery, toast } from '@webmcp-kit/ui';
  import { languageLabel, loadLanguages, versionsOf } from '../../atlas/languages.svelte';
  import { api } from '../../lib/session';
  import {
    channelText,
    formError,
    iso,
    languageVersionText,
    problemText,
    type LibraryView,
    type Release,
  } from './library';

  let { lib, reload }: { lib: LibraryView; reload: () => Promise<void> } = $props();

  const formId = $props.id();
  let editing = $state<Release | null>(null);
  let value = $state('');
  let busy = $state(false);
  let error = $state({ field: '', text: '' });

  function openEdit(r: Release) {
    value = r.language_version ?? '';
    error = { field: '', text: '' };
    editing = r;
    loadLanguages().catch((e: unknown) => (error = { field: '', text: problemText(e) }));
  }
  const versions = $derived(versionsOf(lib.language));

  async function save(e: SubmitEvent) {
    e.preventDefault();
    const r = editing;
    if (!r) return;
    busy = true;
    error = { field: '', text: '' };
    try {
      await api.patch(`/libraries/${lib.id}/releases/${encodeURIComponent(r.version)}`, {
        language_version: value.trim(),
      });
      editing = null;
      toast(`Language version of ${r.version} set to ${value.trim()}.`);
      await reload();
    } catch (err) {
      error = formError(err, ['language_version']);
    } finally {
      busy = false;
    }
  }

  async function remove(r: Release) {
    const ok = await confirmAction({
      title: 'Delete release',
      question: 'Delete release {}?',
      object: r.version,
      consequence: `Its ${r.entries} entries are removed from ${lib.name}; agents no longer find this version.`,
      severity: 'danger',
      confirm: 'Delete release',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/libraries/${lib.id}/releases/${encodeURIComponent(r.version)}`);
      toast(`Release ${r.version} deleted.`);
      await reload();
    } catch (err) {
      toast(problemText(err), 'error');
    }
  }
</script>

{#if lib.releases.length === 0}
  <Empty>
    No releases yet.
    {#if lib.can_maintain}
      Index one from an archive or a Git repository.
    {/if}
    {#snippet action()}
      {#if lib.can_maintain}
        <Button icon="upload" href={hrefQuery(['libraries', String(lib.id)], { tab: 'index' })}>Index a release</Button>
      {:else}
        <Button icon="library" href={href('libraries')}>Back to libraries</Button>
      {/if}
    {/snippet}
  </Empty>
{:else}
  <div class="table-wrap">
    <table class="table table-stack">
      <caption class="sr-only">Releases of {lib.name}</caption>
      <thead>
        <tr>
          <th scope="col">Version</th>
          <th scope="col" class="num">Entries</th>
          <th scope="col">Language version</th>
          <th scope="col">Came in by</th>
          <th scope="col">Indexed</th>
          {#if lib.can_maintain}<th scope="col"><span class="sr-only">Actions</span></th>{/if}
        </tr>
      </thead>
      <tbody>
        {#each lib.releases as r (r.version)}
          <tr>
            <td data-label="Version" class="mono">{r.version}</td>
            <td data-label="Entries" class="num">{r.entries}</td>
            <td data-label="Language version">{languageVersionText(r)}</td>
            <td data-label="Came in by">{channelText(r)}</td>
            <td data-label="Indexed" class="muted">
              {#if r.indexed_at}<Time iso={iso(r.indexed_at)} />{:else}not yet{/if}
            </td>
            {#if lib.can_maintain}
              <td class="actions">
                <div class="row-actions">
                  <Button icon="pencil" size="sm" onclick={() => openEdit(r)}>
                    Set language version <span class="sr-only">of {r.version}</span>
                  </Button>
                  <Button icon="trash-2" size="sm" variant="danger" onclick={() => remove(r)}>
                    Delete <span class="sr-only">{r.version}</span>
                  </Button>
                </div>
              </td>
            {/if}
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{/if}

{#if editing}
  <Dialog open title="Set language version" size="sm" onclose={() => (editing = null)}>
    <form id={formId} class="stack" onsubmit={save}>
      <p>Release <strong class="mono">{editing.version}</strong> of {lib.name}.</p>
      <Field
        label="Language version"
        help="The {languageLabel(lib.language)} version this release is built for; projects on it or newer use it."
        error={error.text}
      >
        {#snippet children(f)}
          <select
            class="input input-narrow"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            required
            bind:value
          >
            {#if value && !versions.includes(value)}<option {value}>{value} (detected, not in the list)</option>{/if}
            {#each versions as v (v)}<option value={v}>{v}</option>{/each}
          </select>
        {/snippet}
      </Field>
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (editing = null)}>Cancel</Button>
      <Button icon="check" variant="primary" type="submit" form={formId} disabled={busy}>Save</Button>
    {/snippet}
  </Dialog>
{/if}
