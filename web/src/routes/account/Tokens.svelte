<script lang="ts">
  // The member's own indexing tokens: issue one (secret shown once), revoke one.
  import {
    ApiError,
    Badge,
    Button,
    Dialog,
    Empty,
    Field,
    Secret,
    Skeleton,
    Status,
    Time,
    confirmAction,
    errorText,
    toast,
  } from '@webmcp-kit/ui';
  import { tick } from 'svelte';
  import { api } from '../../lib/session';

  interface Token {
    id: number;
    label: string;
    hint: string;
    library: string | null;
    active: boolean;
    created_at: number;
    expires_at: number;
    last_used_at: number | null;
    revoked_at: number | null;
    via: string;
  }
  interface Library {
    id: number;
    name: string;
    can_maintain: boolean;
  }

  const MAX_DAYS = 90;
  const DEFAULT_DAYS = 30;

  let tokens = $state<Token[] | null>(null);
  let loadError = $state('');
  let maintained = $state<Library[]>([]);

  let creating = $state(false);
  let label = $state('');
  let library = $state('');
  let days = $state<number | ''>(DEFAULT_DAYS);
  let fieldErrors = $state<Record<string, string>>({});
  let formError = $state('');
  let busy = $state(false);

  let secret = $state<{ label: string; value: string } | null>(null);
  let secretBox: HTMLElement | undefined = $state();

  const iso = (ms: number) => new Date(ms).toISOString();
  const nameOf = (t: Token) => t.label || `token …${t.hint}`;

  async function load() {
    try {
      tokens = (await api.get<{ items: Token[] }>('/indexing-tokens')).items;
      loadError = '';
    } catch (e) {
      loadError = errorText(e);
    }
  }
  async function loadLibraries() {
    try {
      maintained = (await api.get<{ items: Library[] }>('/libraries')).items.filter((l) => l.can_maintain);
    } catch {
      maintained = [];
    }
  }
  void load();
  void loadLibraries();

  function openNew() {
    label = '';
    library = '';
    days = DEFAULT_DAYS;
    fieldErrors = {};
    formError = '';
    creating = true;
  }

  async function create(e?: SubmitEvent) {
    e?.preventDefault();
    busy = true;
    fieldErrors = {};
    formError = '';
    const body: Record<string, unknown> = { label: label.trim() };
    if (library !== '') body.library = Number(library);
    body.days = days === '' ? DEFAULT_DAYS : days;
    try {
      const made = await api.post<Token & { secret: string }>('/indexing-tokens', body);
      creating = false;
      secret = { label: nameOf(made), value: made.secret };
      toast(`Token ${nameOf(made)} was created.`);
      await load();
      await tick();
      secretBox?.scrollIntoView?.({ block: 'nearest' });
    } catch (err) {
      const field = err instanceof ApiError ? err.problem?.field : undefined;
      if (field && ['label', 'library', 'days'].includes(field)) fieldErrors = { [field]: errorText(err) };
      else formError = errorText(err);
    } finally {
      busy = false;
    }
  }

  async function done() {
    secret = null;
    await tick();
    document.getElementById('new-token-button')?.focus();
  }

  async function revoke(t: Token) {
    const ok = await confirmAction({
      title: 'Revoke token',
      question: 'Revoke the indexing token {}?',
      object: nameOf(t),
      consequence: 'Scripts using it are refused from now on. This cannot be undone.',
      severity: 'danger',
      confirm: 'Revoke',
      icon: 'ban',
    });
    if (!ok) return;
    try {
      await api.del(`/credentials/${t.id}`);
      toast(`${nameOf(t)} was revoked.`);
      await load();
    } catch (err) {
      toast(errorText(err), 'error');
    }
  }
</script>

<section class="stack" aria-labelledby="tokens-heading">
  <div class="section-head">
    <h2 id="tokens-heading">Indexing tokens</h2>
    <Button icon="plus" variant="primary" id="new-token-button" onclick={openNew}>New token</Button>
  </div>
  <p class="muted">
    A token lets a script on your machine send code to libraries you maintain. It never has more rights than you have
    when it is used, and it cannot search or read code.
  </p>

  {#if secret}
    <div bind:this={secretBox}>
      <Secret secret={secret.value} copyLabel="Copy token" ondone={done}>
        New indexing token <strong>{secret.label}</strong>
      </Secret>
    </div>
  {/if}

  {#if loadError}
    <Status>{loadError}</Status>
  {:else if !tokens}
    <Skeleton kind="rows" count={3} label="Loading your tokens…" />
  {:else if tokens.length === 0}
    <Empty>
      You have no indexing tokens yet.
      {#snippet action()}<Button icon="plus" onclick={openNew}>New token</Button>{/snippet}
    </Empty>
  {:else}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">Your indexing tokens</caption>
        <thead>
          <tr>
            <th scope="col">Label</th>
            <th scope="col">Library</th>
            <th scope="col">Created</th>
            <th scope="col">Expires</th>
            <th scope="col">Last used</th>
            <th scope="col">State</th>
            <th scope="col"><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each tokens as t (t.id)}
            <tr class:dim={!t.active}>
              <td data-label="Label"><strong>{t.label || '–'}</strong> <span class="muted mono">…{t.hint}</span></td>
              <td data-label="Library">
                {#if t.library}<code>{t.library}</code>{:else}<span class="muted">All I may index</span>{/if}
              </td>
              <td data-label="Created" class="nowrap"><Time iso={iso(t.created_at)} /></td>
              <td data-label="Expires" class="nowrap">
                {#if t.active}<Time iso={iso(t.expires_at)} mode="until" />{:else if t.revoked_at}<span
                    class="muted"
                    title="Revoked: it no longer expires"
                  >
                    —
                  </span>{:else}<Time iso={iso(t.expires_at)} mode="exact" />{/if}
              </td>
              <td data-label="Last used" class="nowrap">
                {#if t.last_used_at}<Time iso={iso(t.last_used_at)} />{:else}<span class="muted">never</span>{/if}
              </td>
              <td data-label="State">
                {#if t.active}<Badge tone="success" icon="circle-check">Active</Badge>
                {:else if t.revoked_at}<Badge icon="ban">Revoked</Badge>
                {:else}<Badge icon="history">Expired</Badge>{/if}
              </td>
              <td class="actions">
                {#if t.active}
                  <Button
                    icon="ban"
                    size="sm"
                    variant="danger"
                    aria-label="Revoke {nameOf(t)}"
                    onclick={() => revoke(t)}
                  >
                    Revoke
                  </Button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if creating}
  <Dialog open title="New indexing token" onclose={() => (creating = false)}>
    <form id="new-token" class="stack" onsubmit={create}>
      <Field label="Label" help="What the token is for, e.g. the machine or the build job." error={fieldErrors.label}>
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            maxlength="100"
            autocomplete="off"
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={label}
          />
        {/snippet}
      </Field>
      <Field
        label="Library"
        help="One library you maintain, or every library you may index."
        error={fieldErrors.library}
      >
        {#snippet children(f)}
          <select
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={library}
          >
            <option value="">All libraries I may index</option>
            {#each maintained as l (l.id)}<option value={String(l.id)}>{l.name}</option>{/each}
          </select>
        {/snippet}
      </Field>
      <Field label="Lifetime in days" help="1 to {MAX_DAYS} days." error={fieldErrors.days}>
        {#snippet children(f)}
          <input
            class="input input-narrow"
            type="number"
            id={f.id}
            min="1"
            max={MAX_DAYS}
            step="1"
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={days}
          />
        {/snippet}
      </Field>
      {#if formError}<Status>{formError}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (creating = false)}>Cancel</Button>
      <Button icon="key-round" variant="primary" type="submit" form="new-token" disabled={busy}>Create</Button>
    {/snippet}
  </Dialog>
{/if}
