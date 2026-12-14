<script lang="ts">
  // Tab Libraries: the project's libraries under their aliases. The owner adds, changes and removes them.
  import { Badge, Button, Empty, confirmAction, href, toast } from '@webmcp-kit/ui';
  import { languageLabel } from '../../atlas/languages.svelte';
  import { api } from '../../lib/session';
  import LibraryDialog from './LibraryDialog.svelte';
  import { problemText, type Project, type ProjectLibrary } from './project';

  let { project, onchange }: { project: Project; onchange: (p: Project) => void } = $props();

  /** The library being changed, 'new' while adding one, null when no dialog is open. */
  let editing = $state<ProjectLibrary | 'new' | null>(null);

  function saved(p: Project, message: string) {
    editing = null;
    onchange(p);
    toast(message);
  }

  async function remove(l: ProjectLibrary) {
    if (l.library_id === undefined) return;
    const ok = await confirmAction({
      title: 'Remove library',
      question: 'Remove {} from this project?',
      object: l.alias,
      consequence: 'Agents connected to this project no longer find it. The library itself stays.',
      severity: 'warning',
      confirm: 'Remove',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/projects/${project.id}/libraries/${l.library_id}`);
      onchange(await api.get<Project>(`/projects/${project.id}`));
      toast(`${l.alias} was removed from the project.`);
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }
</script>

<section class="stack" aria-labelledby="libraries-heading">
  <div class="section-head">
    <h2 id="libraries-heading">Libraries</h2>
    {#if project.mine && project.libraries.length > 0}
      <Button icon="plus" variant="primary" onclick={() => (editing = 'new')}>Add a library</Button>
    {/if}
  </div>
  {#if project.libraries.length === 0}
    <Empty>
      This project has no libraries yet, so an agent will find nothing in it.
      {#snippet action()}
        {#if project.mine}<Button icon="plus" variant="primary" onclick={() => (editing = 'new')}>
            Add a library
          </Button>{/if}
      {/snippet}
    </Empty>
  {:else}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">Libraries of this project</caption>
        <thead>
          <tr>
            <th scope="col">Name in the project</th>
            <th scope="col">Library</th>
            <th scope="col">Release</th>
            <th scope="col">For you</th>
            {#if project.mine}<th scope="col"><span class="sr-only">Actions</span></th>{/if}
          </tr>
        </thead>
        <tbody>
          {#each project.libraries as l (l.alias)}
            <tr>
              <td data-label="Name in the project"><strong class="mono">{l.alias}</strong></td>
              <td data-label="Library">
                {#if l.available && l.library_id !== undefined}
                  <a href={href('libraries', String(l.library_id))}>{l.name}</a>
                  {#if l.language_mismatch}
                    <div>
                      <Badge tone="warning" icon="triangle-alert">
                        {languageLabel(l.language ?? '')} library in a {languageLabel(project.language)} project
                      </Badge>
                      <span class="muted">
                        Added before projects took only their own language; remove it to keep the project consistent.
                      </span>
                    </div>
                  {/if}
                {:else}
                  <span class="muted">not readable by you</span>
                {/if}
              </td>
              <td data-label="Release">
                {#if l.pinned_version}<span class="mono">{l.pinned_version}</span>{:else}<span class="muted">
                    Newest fitting
                  </span>{/if}
              </td>
              <td data-label="For you">
                {#if l.available}
                  <Badge tone="success" icon="circle-check">Available</Badge>
                {:else}
                  <Badge tone="warning" icon="eye-off" title="Skipped when you search this project">
                    Not available
                  </Badge>
                {/if}
              </td>
              {#if project.mine}
                <td class="actions">
                  {#if l.library_id !== undefined}
                    <span class="row-actions">
                      <Button icon="pencil" size="sm" aria-label="Change {l.alias}" onclick={() => (editing = l)}>
                        Change
                      </Button>
                      <Button
                        icon="trash-2"
                        size="sm"
                        variant="danger"
                        aria-label="Remove {l.alias}"
                        onclick={() => remove(l)}
                      >
                        Remove
                      </Button>
                    </span>
                  {/if}
                </td>
              {/if}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if editing !== null}
  <LibraryDialog
    {project}
    library={editing === 'new' ? null : editing}
    onclose={() => (editing = null)}
    onsaved={saved}
  />
{/if}
