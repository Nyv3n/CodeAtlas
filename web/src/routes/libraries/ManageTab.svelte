<script lang="ts">
  // Tab Manage (owner, administrators for global libraries): rename, the visibility (administrators change it here,
  // everyone else reads it) and deleting the library after a confirmation that names what is lost.
  import { Button, Dialog, Field, Status, confirmAction, href, toast } from '@webmcp-kit/ui';
  import { toggleVisibility } from '../../atlas/visibility';
  import { api, session } from '../../lib/session';
  import { formError, plural, problemText, type LibraryView } from './library';

  let { lib, reload }: { lib: LibraryView; reload: () => Promise<void> } = $props();

  const uid = $props.id();
  let renaming = $state(false);
  let name = $state('');
  let busy = $state(false);
  let error = $state({ field: '', text: '' });

  function openRename() {
    name = lib.name;
    error = { field: '', text: '' };
    renaming = true;
  }

  // Live check while typing (debounced): the server answers what the rename would, without renaming.
  const checkDelay = 300;
  let checkTimer: ReturnType<typeof setTimeout> | undefined;
  let checkSeq = 0;
  function stopCheck() {
    clearTimeout(checkTimer);
    checkSeq++;
  }
  $effect(() => stopCheck);
  function closeRename() {
    stopCheck();
    renaming = false;
  }
  function scheduleCheck() {
    clearTimeout(checkTimer);
    const seq = ++checkSeq;
    const wanted = name.trim();
    if (error.field === 'name') error = { field: '', text: '' };
    if (!wanted || wanted === lib.name) return;
    checkTimer = setTimeout(async () => {
      try {
        await api.get(`/libraries/${lib.id}/name-check?name=${encodeURIComponent(wanted)}`);
      } catch (err) {
        const found = formError(err, ['name']);
        if (seq === checkSeq && found.field === 'name') error = found;
      }
    }, checkDelay);
  }

  async function rename(e: SubmitEvent) {
    e.preventDefault();
    stopCheck();
    busy = true;
    error = { field: '', text: '' };
    try {
      const v = await api.patch<LibraryView>(`/libraries/${lib.id}`, { name: name.trim() });
      renaming = false;
      toast(`Renamed to ${v.name}.`);
      await reload();
    } catch (err) {
      error = formError(err, ['name']);
    } finally {
      busy = false;
    }
  }

  async function remove() {
    const ok = await confirmAction({
      title: 'Delete library',
      question: 'Delete {} for good?',
      object: lib.name,
      consequence:
        `Its ${plural(lib.releases.length, 'release')} with all their entries, and all notes and descriptions on it, are lost; ` +
        'projects that use it lose it. This cannot be undone.',
      severity: 'danger',
      confirm: 'Delete library',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/libraries/${lib.id}`);
      toast(`Library ${lib.name} deleted.`);
      window.location.hash = href('libraries');
    } catch (err) {
      toast(problemText(err), 'error');
    }
  }
</script>

<section class="stack" aria-labelledby="{uid}-name">
  <div class="section-head">
    <h2 id="{uid}-name">Name</h2>
    <Button icon="pencil" onclick={openRename}>Rename</Button>
  </div>
  <p>The library is called <strong class="mono">{lib.name}</strong>. Agents and projects find it under this name.</p>
</section>

<section class="stack" aria-labelledby="{uid}-visibility">
  <div class="section-head">
    <h2 id="{uid}-visibility">Visibility</h2>
    {#if session.account?.admin}
      <Button
        icon={lib.visibility === 'global' ? 'lock' : 'users'}
        onclick={async () => {
          if (await toggleVisibility(lib)) await reload();
        }}
      >
        {lib.visibility === 'global' ? 'Make private' : 'Make global'}
      </Button>
    {/if}
  </div>
  <p>
    {#if lib.visibility === 'global'}
      This library is <strong>global</strong>: every member can read it.
    {:else}
      This library is <strong>private</strong>: only the owner and the members on the Access tab can read it.
    {/if}
    {#if !session.account?.admin}Only an administrator changes the visibility.{/if}
  </p>
</section>

<section class="stack" aria-labelledby="{uid}-delete">
  <h2 id="{uid}-delete">Delete library</h2>
  <p class="muted">Removes the library with its releases, notes and descriptions.</p>
  <div><Button icon="trash-2" variant="danger" onclick={remove}>Delete library</Button></div>
</section>

{#if renaming}
  <Dialog open title="Rename library" size="sm" onclose={closeRename}>
    <form id="{uid}-rename" class="stack" onsubmit={rename}>
      <Field label="Name" help="Letters, digits, '.', '_' or '-'." error={error.field === 'name' ? error.text : ''}>
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            autocomplete="off"
            required
            bind:value={name}
            oninput={scheduleCheck}
          />
        {/snippet}
      </Field>
      {#if error.text && !error.field}<Status>{error.text}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={closeRename}>Cancel</Button>
      <Button
        icon="pencil"
        variant="primary"
        type="submit"
        form="{uid}-rename"
        disabled={busy || error.field === 'name'}
      >
        Rename
      </Button>
    {/snippet}
  </Dialog>
{/if}
