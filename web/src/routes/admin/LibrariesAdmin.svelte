<script lang="ts">
  // Every library as metadata only (administrators manage but do not read private content): visibility and owner.
  import {
    ApiError,
    Badge,
    Button,
    Dialog,
    Empty,
    Field,
    Skeleton,
    Status,
    Time,
    confirmAction,
    errorText,
    toast,
  } from '@webmcp-kit/ui';
  import { findMembers, notSignedInYet, pickable, type Candidate } from '../../atlas/members';
  import { api } from '../../lib/session';

  interface Person {
    id: number;
    email: string;
    name: string;
  }
  interface Library {
    id: number;
    name: string;
    language: string;
    owner: Person;
    visibility: 'private' | 'global';
    releases: unknown[];
    created_at: number;
  }

  let libraries = $state<Library[] | null>(null);
  let loadError = $state('');

  // Change-owner dialog.
  let target = $state<Library | null>(null);
  let find = $state('');
  let found = $state<Candidate[] | null>(null);
  let picked = $state('');
  let findError = $state('');
  let formError = $state('');
  let busy = $state(false);

  const iso = (ms: number) => new Date(ms).toISOString();

  async function load() {
    try {
      libraries = (await api.get<{ items: Library[] }>('/admin/libraries')).items;
      loadError = '';
    } catch (e) {
      loadError = errorText(e);
    }
  }
  void load();

  async function setVisibility(l: Library) {
    const to = l.visibility === 'global' ? 'private' : 'global';
    const ok = await confirmAction({
      title: to === 'global' ? 'Make library global' : 'Make library private',
      question: `Make {} ${to}?`,
      object: l.name,
      consequence:
        to === 'global'
          ? 'Every member can then read it and add it to their projects.'
          : 'Members without a grant lose read access, and their projects stop finding it.',
      severity: 'warning',
      confirm: to === 'global' ? 'Make global' : 'Make private',
      icon: to === 'global' ? 'users' : 'lock',
    });
    if (!ok) return;
    try {
      await api.post(`/admin/libraries/${l.id}/visibility`, { visibility: to });
      toast(`${l.name} is now ${to}.`);
      await load();
    } catch (e) {
      toast(errorText(e), 'error');
    }
  }

  function openOwner(l: Library) {
    target = l;
    find = '';
    found = null;
    picked = '';
    findError = '';
    formError = '';
  }

  async function search(e?: Event) {
    e?.preventDefault();
    findError = '';
    try {
      found = (await findMembers(find.trim())).filter((p) => p.id !== target?.owner.id);
      picked = '';
    } catch (err) {
      findError = errorText(err);
    }
  }

  async function changeOwner() {
    const l = target;
    const who = found?.filter(pickable).find((p) => String(p.id) === picked);
    if (!l) return;
    if (!who) {
      formError = 'Pick the new owner first.';
      return;
    }
    busy = true;
    formError = '';
    try {
      await api.post(`/admin/libraries/${l.id}/owner`, { member: who.id });
      target = null;
      toast(`${l.name} now belongs to ${who.email}.`);
      await load();
    } catch (err) {
      formError =
        err instanceof ApiError && err.problem?.suggestion
          ? `${errorText(err)} (${err.problem.suggestion})`
          : errorText(err);
    } finally {
      busy = false;
    }
  }
</script>

<section class="stack" aria-labelledby="libraries-heading">
  <h2 id="libraries-heading">Libraries</h2>
  <p class="muted">
    Every library, as metadata only: administrators manage visibility and ownership but do not read private code.
  </p>
  {#if loadError}
    <Status>{loadError}</Status>
  {:else if !libraries}
    <Skeleton kind="rows" count={4} label="Loading the libraries…" />
  {:else if libraries.length === 0}
    <Empty>No library exists yet.</Empty>
  {:else}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">All libraries</caption>
        <thead>
          <tr>
            <th scope="col">Library</th>
            <th scope="col">Owner</th>
            <th scope="col">Visibility</th>
            <th scope="col" class="num">Releases</th>
            <th scope="col">Created</th>
            <th scope="col"><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each libraries as l (l.id)}
            <tr>
              <td data-label="Library"><strong>{l.name}</strong> <span class="muted">{l.language}</span></td>
              <td data-label="Owner">{l.owner.name} <span class="muted">{l.owner.email}</span></td>
              <td data-label="Visibility">
                {#if l.visibility === 'global'}<Badge tone="info" icon="users">Global</Badge>{:else}<Badge icon="lock">
                    Private
                  </Badge>{/if}
              </td>
              <td data-label="Releases" class="num">{l.releases.length}</td>
              <td data-label="Created" class="nowrap"><Time iso={iso(l.created_at)} /></td>
              <td class="actions">
                <div class="row-actions">
                  <Button
                    icon={l.visibility === 'global' ? 'lock' : 'users'}
                    size="sm"
                    aria-label="Make {l.name} {l.visibility === 'global' ? 'private' : 'global'}"
                    onclick={() => setVisibility(l)}
                  >
                    {l.visibility === 'global' ? 'Make private' : 'Make global'}
                  </Button>
                  <Button
                    icon="circle-user"
                    size="sm"
                    aria-label="Change owner of {l.name}"
                    onclick={() => openOwner(l)}
                  >
                    Change owner
                  </Button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if target}
  <Dialog open title="Change owner" onclose={() => (target = null)}>
    <p>New owner of <strong>{target.name}</strong>, now owned by {target.owner.email}.</p>
    <form class="form-inline" role="search" onsubmit={search}>
      <Field label="Find a member" help="At least 2 characters of a name or email." error={findError}>
        {#snippet children(f)}
          <input
            class="input"
            type="search"
            id={f.id}
            autocomplete="off"
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={find}
          />
        {/snippet}
      </Field>
      <Button icon="search" type="submit">Search</Button>
    </form>
    {#if found && found.length === 0}
      <p class="muted">No other member matches.</p>
    {:else if found}
      <fieldset class="stack-sm">
        <legend>Members</legend>
        {#each found as p (p.email)}
          {#if pickable(p)}
            <label class="row">
              <input class="check" type="radio" name="new-owner" value={String(p.id)} bind:group={picked} />{p.name}
              <span class="muted">{p.email}</span>
            </label>
          {:else}
            <p class="row muted">{p.email}: {notSignedInYet}</p>
          {/if}
        {/each}
      </fieldset>
    {/if}
    {#if formError}<Status>{formError}</Status>{/if}
    {#snippet actions()}
      <Button icon="x" onclick={() => (target = null)}>Cancel</Button>
      <Button icon="circle-user" variant="primary" disabled={busy} onclick={changeOwner}>Change owner</Button>
    {/snippet}
  </Dialog>
{/if}
