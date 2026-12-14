<script lang="ts">
  // Tab Sharing (owner): the members the project is shared with, and sharing with a member found by search.
  // Sharing a project never grants access to its libraries.
  import { Button, Empty, Field, Status, confirmAction, toast } from '@webmcp-kit/ui';
  import { api } from '../../lib/session';
  import { findMembers, notSignedInYet, pickable, type Candidate } from '../../atlas/members';
  import { problemText, type Person, type Project } from './project';

  let {
    project,
    onchange,
    onreload,
  }: { project: Project; onchange: (p: Project) => void; onreload: () => Promise<void> } = $props();

  const members = $derived(project.members ?? []);

  let q = $state('');
  let found = $state<Candidate[] | null>(null);
  let searchError = $state('');
  let searching = $state(false);

  async function search(e: SubmitEvent) {
    e.preventDefault();
    searching = true;
    searchError = '';
    try {
      found = (await findMembers(q.trim())).filter((m) => m.id !== project.owner.id);
    } catch (err) {
      searchError = problemText(err);
    } finally {
      searching = false;
    }
  }

  async function share(m: Person) {
    try {
      onchange(await api.put<Project>(`/projects/${project.id}/members/${m.id}`));
      toast(`Shared with ${m.name}.`);
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }

  async function remove(m: Person) {
    const ok = await confirmAction({
      title: 'Stop sharing',
      question: 'Stop sharing this project with {}?',
      object: m.name,
      consequence: 'They lose access to the project and their connection credentials for it stop working.',
      severity: 'warning',
      confirm: 'Remove',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/projects/${project.id}/members/${m.id}`);
      await onreload();
      toast(`${m.name} no longer has access to the project.`);
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }
</script>

<div class="stack-lg">
  <section class="stack" aria-labelledby="shared-heading">
    <h2 id="shared-heading">Shared with</h2>
    <p class="muted">
      Members it is shared with can search the project and connect their agents. They see only the libraries they may
      read themselves; sharing grants no access to a library.
    </p>
    {#if members.length === 0}
      <Empty>This project is not shared with anyone. Find a member below to share it.</Empty>
    {:else}
      <div class="table-wrap">
        <table class="table table-stack">
          <caption class="sr-only">Shared with</caption>
          <thead>
            <tr>
              <th scope="col">Member</th>
              <th scope="col">Email</th>
              <th scope="col"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each members as m (m.id)}
              <tr>
                <td data-label="Member"><strong>{m.name}</strong></td>
                <td data-label="Email">{m.email}</td>
                <td class="actions">
                  <Button
                    icon="trash-2"
                    size="sm"
                    variant="danger"
                    aria-label="Remove {m.name}"
                    onclick={() => remove(m)}
                  >
                    Remove
                  </Button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </section>

  <section class="stack" aria-labelledby="share-heading">
    <h2 id="share-heading">Share with a member</h2>
    <form class="form-inline" role="search" onsubmit={search}>
      <Field label="Find a member" help="Name or email.">
        {#snippet children(f)}
          <input
            class="input"
            type="search"
            id={f.id}
            aria-describedby={f.describedby}
            autocomplete="off"
            bind:value={q}
          />
        {/snippet}
      </Field>
      <Button icon="search" type="submit" disabled={searching}>Search</Button>
    </form>
    {#if searchError}<Status>{searchError}</Status>{/if}
    {#if found !== null}
      {#if found.length === 0}
        <Empty>No member matches. Try another part of the name or email.</Empty>
      {:else}
        <ul class="list">
          {#each found as m (m.email)}
            {@const already = members.some((x) => x.id === m.id)}
            <li class="spread">
              <span>
                {#if m.name}<strong>{m.name}</strong>{/if} <span class="muted">{m.email}</span>
              </span>
              {#if !pickable(m)}
                <span class="muted">{notSignedInYet}</span>
              {:else if already}
                <span class="muted">already shared</span>
              {:else}
                {@const who = m}
                <Button icon="send" size="sm" aria-label="Share with {who.name}" onclick={() => share(who)}>
                  Share
                </Button>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  </section>
</div>
