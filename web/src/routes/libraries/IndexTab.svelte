<script lang="ts">
  // Tab Index a release (maintainers): archive upload and fetching a ref of the linked Git repository, both as a job
  // whose line JobLine shows; the owner links, replaces or removes the repository.
  import { Badge, Button, Combobox, Dialog, Field, Status, Time, confirmAction, toast } from '@webmcp-kit/ui';
  import VersionPicker from '../../atlas/VersionPicker.svelte';
  import { api } from '../../lib/session';
  import { uploadArchive } from '../../lib/upload';
  import { trackJob } from './jobs.svelte';
  import { formError, iso, problemText, type LibraryView } from './library';

  let { lib, reload }: { lib: LibraryView; reload: () => Promise<void> } = $props();

  const uid = $props.id();
  const link = $derived(lib.source_link);

  // Archive upload
  let version = $state('');
  let uploadLanguage = $state('');
  let file = $state<File | null>(null);
  let fileInput: HTMLInputElement | undefined = $state();
  let uploading = $state(false);
  let uploadError = $state('');

  async function upload(e: SubmitEvent) {
    e.preventDefault();
    uploadError = '';
    if (!version.trim()) {
      uploadError = 'Enter the version of this release, for example 1.2.0.';
      return;
    }
    if (!file) {
      uploadError = 'Choose a .zip or .tar.gz file.';
      return;
    }
    uploading = true;
    const v = version.trim();
    try {
      const { job } = await uploadArchive(lib.id, v, file, uploadLanguage.trim());
      trackJob(lib.id, job, v);
      toast(`Release ${v} submitted for indexing.`);
      version = '';
      uploadLanguage = '';
      file = null;
      if (fileInput) fileInput.value = '';
    } catch (err) {
      uploadError = problemText(err);
    } finally {
      uploading = false;
    }
  }

  // Fetch from the linked repository
  let ref = $state('');
  let fetchVersion = $state('');
  let fetchLanguage = $state('');
  let fetching = $state(false);
  let fetchError = $state('');

  async function fetchRef(e: SubmitEvent) {
    e.preventDefault();
    fetching = true;
    fetchError = '';
    const r = ref.trim();
    try {
      const { job } = await api.post<{ job: number }>(`/libraries/${lib.id}/fetch`, {
        ref: r,
        version: fetchVersion.trim(),
        language_version: fetchLanguage.trim(),
      });
      trackJob(lib.id, job, fetchVersion.trim() || r.replace(/^v(?=\d)/, ''));
      toast(`Fetching ${r} started.`);
      ref = '';
      fetchVersion = '';
      fetchLanguage = '';
    } catch (err) {
      fetchError = problemText(err);
    } finally {
      fetching = false;
    }
  }

  // Link repository / Replace link
  let linking = $state(false);
  let url = $state('');
  let token = $state('');
  let linkBusy = $state(false);
  let linkError = $state({ field: '', text: '' });

  function openLink() {
    url = link?.url ?? '';
    token = '';
    linkError = { field: '', text: '' };
    linking = true;
  }

  async function saveLink(e: SubmitEvent) {
    e.preventDefault();
    linkBusy = true;
    linkError = { field: '', text: '' };
    try {
      await api.put(`/libraries/${lib.id}/source-link`, { url: url.trim(), token });
      token = '';
      linking = false;
      toast('Repository linked.');
      await reload();
    } catch (err) {
      linkError = formError(err, ['url', 'token']);
    } finally {
      linkBusy = false;
    }
  }

  async function removeLink() {
    if (!link) return;
    const ok = await confirmAction({
      title: 'Remove link',
      question: 'Remove the link to {}?',
      object: link.url,
      consequence:
        'Fetching from this repository stops and the stored token is deleted. Releases already indexed stay.',
      severity: 'danger',
      confirm: 'Remove link',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/libraries/${lib.id}/source-link`);
      toast('Repository link removed.');
      await reload();
    } catch (err) {
      toast(problemText(err), 'error');
    }
  }

  // The releases already indexed, newest first: choosing one replaces it.
  const known = $derived([...lib.releases].reverse().map((r) => ({ value: r.version, label: r.version })));

  const stateText: Record<string, string> = { token_missing: 'token missing', failed: 'last fetch failed' };
</script>

{#if lib.can_maintain}
  <section class="stack" aria-labelledby="{uid}-upload">
    <h2 id="{uid}-upload">Archive upload</h2>
    <form class="stack" aria-labelledby="{uid}-upload" onsubmit={upload}>
      <div class="form-grid">
        <Field label="Version" help="For example 1.2.0. A version that exists is replaced as a whole.">
          {#snippet children(f)}
            <Combobox
              id={f.id}
              describedby={f.describedby}
              options={known}
              emptyText="A new version."
              bind:query={version}
            />
          {/snippet}
        </Field>
        <Field label="Language version" help="Detected from the build files unless you pick one.">
          {#snippet children(f)}
            <VersionPicker
              id={f.id}
              describedby={f.describedby}
              language={lib.language}
              placeholder="Detect from the build files"
              bind:value={uploadLanguage}
            />
          {/snippet}
        </Field>
        <Field label="Archive" help="A .zip or .tar.gz of the sources.">
          {#snippet children(f)}
            <input
              class="input"
              type="file"
              accept=".zip,.jar,.tar.gz,.tgz"
              id={f.id}
              aria-describedby={f.describedby}
              bind:this={fileInput}
              onchange={(ev) => (file = (ev.currentTarget as HTMLInputElement).files?.[0] ?? null)}
            />
          {/snippet}
        </Field>
      </div>
      <div class="form-actions">
        <Button icon="upload" variant="primary" type="submit" disabled={uploading}>Upload</Button>
      </div>
      {#if uploadError}<Status>{uploadError}</Status>{/if}
    </form>
  </section>
{/if}

<section class="stack" aria-labelledby="{uid}-git">
  <div class="section-head">
    <h2 id="{uid}-git">Git repository</h2>
    {#if lib.can_manage}
      <div class="row">
        {#if link}
          <Button icon="link" onclick={openLink}>Replace link</Button>
          <Button icon="trash-2" variant="danger" onclick={removeLink}>Remove link</Button>
        {:else}
          <Button icon="link" onclick={openLink}>Link repository</Button>
        {/if}
      </div>
    {/if}
  </div>
  {#if link}
    <div class="row">
      <span class="mono">{link.url}</span>
      {#if stateText[link.state]}<Badge tone="warning" icon="triangle-alert">{stateText[link.state]}</Badge>{/if}
    </div>
    <p class="muted">
      {#if link.last_fetch_at}
        Last fetch <Time iso={iso(link.last_fetch_at)} />: {link.last_fetch_status === 'ok'
          ? 'succeeded'
          : link.last_fetch_status}
      {:else}
        Not fetched yet.
      {/if}
    </p>
    {#if lib.can_maintain}
      <form class="stack" aria-label="Fetch from the repository" onsubmit={fetchRef}>
        <div class="form-grid">
          <Field label="Tag, branch or commit">
            {#snippet children(f)}
              <input
                class="input"
                id={f.id}
                aria-describedby={f.describedby}
                autocomplete="off"
                required
                bind:value={ref}
              />
            {/snippet}
          </Field>
          <Field label="Version name (optional)" help="Default: derived from the ref, a leading v dropped.">
            {#snippet children(f)}
              <Combobox
                id={f.id}
                describedby={f.describedby}
                options={known}
                emptyText="A new version."
                bind:query={fetchVersion}
              />
            {/snippet}
          </Field>
          <Field label="Language version" help="Detected from the build files unless you pick one.">
            {#snippet children(f)}
              <VersionPicker
                id={f.id}
                describedby={f.describedby}
                language={lib.language}
                placeholder="Detect from the build files"
                bind:value={fetchLanguage}
              />
            {/snippet}
          </Field>
        </div>
        <div class="form-actions">
          <Button icon="download" variant="primary" type="submit" disabled={fetching}>Fetch and index</Button>
        </div>
        {#if fetchError}<Status>{fetchError}</Status>{/if}
      </form>
    {/if}
  {:else}
    <p class="muted">
      No repository is linked.
      {#if !lib.can_manage}The owner can link one.{/if}
    </p>
  {/if}
</section>

{#if linking}
  <Dialog open title={link ? 'Replace link' : 'Link repository'} onclose={() => (linking = false)}>
    <form id="{uid}-link" class="stack" onsubmit={saveLink}>
      <Field
        label="Repository address"
        help="https://host/owner/repo on a host an administrator has permitted."
        error={linkError.field === 'url' ? linkError.text : ''}
      >
        {#snippet children(f)}
          <input
            class="input"
            type="url"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            autocomplete="off"
            required
            bind:value={url}
          />
        {/snippet}
      </Field>
      <Field
        label="Access token"
        help="Stored encrypted and never shown again."
        error={linkError.field === 'token' ? linkError.text : ''}
      >
        {#snippet children(f)}
          <input
            class="input"
            type="password"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            autocomplete="off"
            required
            bind:value={token}
          />
        {/snippet}
      </Field>
      {#if linkError.text && !linkError.field}<Status>{linkError.text}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (linking = false)}>Cancel</Button>
      <Button icon="link" variant="primary" type="submit" form="{uid}-link" disabled={linkBusy}>Link</Button>
    {/snippet}
  </Dialog>
{/if}
