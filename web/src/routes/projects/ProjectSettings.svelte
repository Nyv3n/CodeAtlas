<script lang="ts">
  // Tab Settings (owner): name, language and language version; Delete project.
  import { Button, Field, Status, confirmAction, href, toast } from '@webmcp-kit/ui';
  import { api } from '../../lib/session';
  import VersionSelect from '../../atlas/VersionSelect.svelte';
  import { catalog, loadLanguages, parserNote } from '../../atlas/languages.svelte';
  import { problemField, problemText, type Project } from './project';

  let { project, onchange }: { project: Project; onchange: (p: Project) => void } = $props();
  void loadLanguages().catch(() => {});

  // The form starts from the project as loaded; the page is re-created for another project.
  const initial = (() => project)();
  let name = $state(initial.name);
  let language = $state(initial.language);
  let version = $state(initial.language_version ?? '');
  let formError = $state('');
  let field = $state('');
  let busy = $state(false);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!version) {
      field = 'language_version';
      formError = 'Pick a language version: releases built for it or an older one are used.';
      return;
    }
    busy = true;
    formError = '';
    field = '';
    try {
      const p = await api.patch<Project>(`/projects/${project.id}`, {
        name: name.trim(),
        language,
        language_version: version,
      });
      onchange(p);
      toast('Settings saved.');
    } catch (err) {
      formError = problemText(err);
      field = problemField(err);
    } finally {
      busy = false;
    }
  }

  async function remove() {
    const ok = await confirmAction({
      title: 'Delete project',
      question: 'Delete the project {}?',
      object: project.name,
      consequence:
        'Its connection credentials stop working and members it is shared with lose it. The libraries stay. This cannot be undone.',
      severity: 'danger',
      confirm: 'Delete',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/projects/${project.id}`);
      toast(`${project.name} was deleted.`);
      window.location.hash = href('projects');
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }
</script>

<div class="stack-lg">
  <section class="stack" aria-labelledby="settings-heading">
    <h2 id="settings-heading">Settings</h2>
    <form class="stack" onsubmit={save}>
      <div class="form-grid">
        <Field label="Name" help="1 to 80 characters." error={field === 'name' ? formError : undefined}>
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
      </div>
      <p class="muted">{parserNote}</p>
      <div class="form-actions">
        <Button icon="check" variant="primary" type="submit" disabled={busy}>Save</Button>
      </div>
      {#if formError && !['name', 'language', 'language_version'].includes(field)}<Status>{formError}</Status>{/if}
    </form>
  </section>

  <section class="stack" aria-labelledby="delete-heading">
    <h2 id="delete-heading">Delete project</h2>
    <p class="muted">Deleting ends every connection credential of the project. The libraries are not touched.</p>
    <div><Button icon="trash-2" variant="danger" onclick={remove}>Delete project</Button></div>
  </section>
</div>
