<script lang="ts">
  // The notes on an entry name (FR-035): text, author, the releases it applies to and when. Notes are hints from
  // members, never facts about the code. A member adds notes and deletes their own (after confirmation); notes of
  // others have no delete action here.
  import { Button, Field, Skeleton, Status, Tag, Time, confirmAction, toast } from '@webmcp-kit/ui';
  import { api } from '../lib/session';
  import { withView } from '../lib/view.svelte';
  import HintLabel from './HintLabel.svelte';
  import { isoOf, problemText, projectBody, type ToolError } from './explore';

  interface Note {
    id: number;
    text: string;
    author: string;
    kind: string;
    versions: string;
    created_at: number;
    library: string;
    mine: boolean;
  }
  interface Props {
    fqn: string;
    /** The library's name (alias) the entry belongs to. */
    library: string;
  }
  let { fqn, library }: Props = $props();

  let notes = $state<Note[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let text = $state('');
  let versions = $state('*');
  let formError = $state('');
  let busy = $state(false);

  async function load() {
    error = '';
    try {
      const a = await api.get<{ items?: Note[] } & ToolError>(withView('/notes', { fqn, library }));
      if (a.error) error = a.error;
      notes = a.items ?? [];
    } catch (e) {
      error = problemText(e);
    } finally {
      loaded = true;
    }
  }
  void load();

  async function add(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    formError = '';
    try {
      const a = await api.post<{ id?: number } & ToolError>('/notes', {
        fqn,
        text: text.trim(),
        versions: versions.trim(),
        library,
        ...projectBody(),
      });
      if (a.error) {
        formError = a.error;
        return;
      }
      text = '';
      versions = '*';
      toast('Note added.');
      await load();
    } catch (err) {
      formError = problemText(err);
    } finally {
      busy = false;
    }
  }

  async function remove(n: Note) {
    const ok = await confirmAction({
      title: 'Delete note',
      question: 'Delete the note {}?',
      object: n.text,
      consequence: 'The note is gone for everyone who reads this library, agents included.',
      confirm: 'Delete',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(withView(`/notes/${n.id}`));
      toast('Note deleted.');
      await load();
    } catch (err) {
      toast(problemText(err), 'error');
    }
  }

  const releases = (v: string) => (v === '*' || v === '' ? 'all releases' : `releases ${v}`);
</script>

<section class="stack" aria-labelledby="notes-h">
  <div class="section-head">
    <h2 id="notes-h">Notes</h2>
    <HintLabel source="note" />
  </div>
  <p class="muted">Notes are hints that members and their agents wrote; they are not facts about the code.</p>
  {#if !loaded}
    <Skeleton kind="text" count={2} label="Loading the notes…" />
  {:else}
    {#if error}<Status>{error}</Status>{/if}
    {#if notes.length === 0 && !error}
      <p class="muted">No notes yet. Add the first one below.</p>
    {:else if notes.length}
      <ul class="list">
        {#each notes as n (n.id)}
          <li class="spread">
            <div class="stack-sm">
              <p>{n.text}</p>
              <span class="muted">
                {#if n.kind && n.kind !== 'note'}<Tag>{n.kind}</Tag>{/if}
                by {n.author}, {releases(n.versions)}, <Time iso={isoOf(n.created_at)} />
              </span>
            </div>
            {#if n.mine}
              <Button icon="trash-2" size="sm" variant="danger" onclick={() => remove(n)}>Delete</Button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  {/if}

  <form class="stack-sm" onsubmit={add} aria-label="Add a note">
    <Field label="Note" help="What should others know about this name? Up to a few sentences.">
      {#snippet children(f)}
        <textarea class="input" rows="3" id={f.id} aria-describedby={f.describedby} bind:value={text}></textarea>
      {/snippet}
    </Field>
    <Field label="Releases" help="* for all releases, or e.g. 1.1.0">
      {#snippet children(f)}
        <input class="input input-narrow" id={f.id} aria-describedby={f.describedby} bind:value={versions} />
      {/snippet}
    </Field>
    <div class="form-actions">
      <Button icon="plus" type="submit" variant="primary" disabled={busy}>Add note</Button>
    </div>
    {#if formError}<Status>{formError}</Status>{/if}
  </form>
</section>
