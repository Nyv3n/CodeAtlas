<script lang="ts">
  // Tab Sharing (owner): the members the project is shared with, and sharing with a member found by search.
  // Sharing a project never grants access to its libraries.
  import { Button, Empty, confirmAction, toast } from '@webmcp-kit/ui';
  import { api } from '../../lib/session';
  import MemberPicker from '../../atlas/MemberPicker.svelte';
  import type { Member } from '../../atlas/members';
  import { problemText, type Person, type Project } from './project';

  let {
    project,
    onchange,
    onreload,
  }: { project: Project; onchange: (p: Project) => void; onreload: () => Promise<void> } = $props();

  const members = $derived(project.members ?? []);

  let chosen = $state<Member | null>(null);
  let shareError = $state('');
  let sharing = $state(false);
  // The picker starts afresh after each share (its text and pick are its own).
  let pickerKey = $state(0);
  const already = $derived(chosen !== null && members.some((x) => x.id === chosen!.id));

  async function share(e: SubmitEvent) {
    e.preventDefault();
    const m = chosen;
    if (!m || already) return;
    sharing = true;
    shareError = '';
    try {
      onchange(await api.put<Project>(`/projects/${project.id}/members/${m.id}`));
      toast(`Shared with ${m.name || m.email}.`);
      chosen = null;
      pickerKey++;
    } catch (err) {
      shareError = problemText(err);
    } finally {
      sharing = false;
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
    <form class="form-inline" aria-labelledby="share-heading" onsubmit={share}>
      {#key pickerKey}
        <MemberPicker
          label="Find a member"
          help="Part of a name or an email address."
          exclude={[project.owner.id]}
          bind:chosen
          error={already ? `Already shared with ${chosen?.name || chosen?.email}.` : shareError}
        />
      {/key}
      <Button icon="send" variant="primary" type="submit" disabled={!chosen || already || sharing}>Share</Button>
    </form>
  </section>
</div>
