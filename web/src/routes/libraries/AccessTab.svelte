<script lang="ts">
  // Tab Access (owner, administrators for global libraries): who may read or index the library; remove a grant after
  // confirmation; give a member access by searching members (at least two characters) and granting a level.
  import { Button, Dialog, Empty, Field, Skeleton, Status, Time, confirmAction, toast } from '@webmcp-kit/ui';
  import { api, session } from '../../lib/session';
  import MemberPicker from '../../atlas/MemberPicker.svelte';
  import type { Member } from '../../atlas/members';
  import { iso, levelLabel, problemText, type Grant, type LibraryView, type Page } from './library';

  let { lib }: { lib: LibraryView } = $props();

  const uid = $props.id();
  let grants = $state<Grant[]>([]);
  let loaded = $state(false);
  let loadError = $state('');

  async function load() {
    try {
      grants = (await api.get<Page<Grant>>(`/libraries/${lib.id}/grants`)).items;
      loadError = '';
    } catch (e) {
      loadError = problemText(e);
    } finally {
      loaded = true;
    }
  }
  void load();

  const isOwner = $derived(session.account?.id === lib.owner.id);

  async function remove(g: Grant) {
    const ok = await confirmAction({
      title: 'Remove access',
      question: 'Remove the access of {}?',
      object: g.email,
      consequence: `They can no longer read ${lib.name}${g.level === 'maintain' ? ' or index releases of it' : ''}.`,
      severity: 'danger',
      confirm: 'Remove',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/libraries/${lib.id}/grants/${g.id}`);
      toast(`${g.email} no longer has access.`);
      await load();
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }

  // Give a member access
  const levels = [
    { value: 'read', label: 'read' },
    { value: 'maintain', label: 'read and index' },
  ];
  let granting = $state(false);
  let level = $state('read');
  let chosen = $state<Member | null>(null);
  let grantError = $state('');
  let grantBusy = $state(false);

  function openGrant() {
    level = 'read';
    chosen = null;
    grantError = '';
    granting = true;
  }

  async function grant(e: SubmitEvent) {
    e.preventDefault();
    const p = chosen;
    if (!p) return;
    grantBusy = true;
    grantError = '';
    try {
      const g = await api.put<Grant>(`/libraries/${lib.id}/grants/${p.id}`, { level });
      granting = false;
      toast(`${g.email} may now ${levelLabel(g.level)}.`);
      await load();
    } catch (err) {
      grantError = problemText(err);
    } finally {
      grantBusy = false;
    }
  }
</script>

<section class="stack" aria-labelledby="{uid}-head">
  <div class="section-head">
    <h2 id="{uid}-head">Members with access</h2>
    <Button icon="plus" variant="primary" onclick={openGrant}>Give a member access</Button>
  </div>
  <p class="muted">
    The owner, {lib.owner.email}, always has full access. To change a member's level, grant it again.
  </p>

  {#if !loaded}
    <Skeleton kind="rows" count={3} label="Loading who has access…" />
  {:else if loadError}
    <Status>{loadError}</Status>
  {:else if grants.length === 0}
    <Empty>
      {isOwner ? 'Only you have access to this library.' : 'Only the owner has access to this library.'}
      {#snippet action()}<Button icon="plus" onclick={openGrant}>Give a member access</Button>{/snippet}
    </Empty>
  {:else}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">Members with access to {lib.name}</caption>
        <thead>
          <tr>
            <th scope="col">Member</th>
            <th scope="col">Level</th>
            <th scope="col">Granted</th>
            <th scope="col"><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each grants as g (g.id)}
            <tr>
              <td data-label="Member">
                <strong>{g.name}</strong>
                <div class="muted">{g.email}</div>
              </td>
              <td data-label="Level">{levelLabel(g.level)}</td>
              <td data-label="Granted" class="muted"><Time iso={iso(g.granted_at)} /></td>
              <td class="actions">
                <div class="row-actions">
                  <Button icon="trash-2" size="sm" variant="danger" onclick={() => remove(g)}>
                    Remove <span class="sr-only">{g.name}</span>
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

{#if granting}
  <Dialog open title="Give a member access" onclose={() => (granting = false)}>
    <form id="{uid}-grant" class="stack" onsubmit={grant}>
      <div class="form-grid">
        <MemberPicker label="Name or email" bind:chosen error={grantError} />
        <Field label="Level">
          {#snippet children(f)}
            <select class="input" id={f.id} aria-describedby={f.describedby} bind:value={level}>
              {#each levels as l (l.value)}<option value={l.value}>{l.label}</option>{/each}
            </select>
          {/snippet}
        </Field>
      </div>
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (granting = false)}>Cancel</Button>
      <Button icon="check" variant="primary" type="submit" form="{uid}-grant" disabled={!chosen || grantBusy}>
        Grant
      </Button>
    {/snippet}
  </Dialog>
{/if}
