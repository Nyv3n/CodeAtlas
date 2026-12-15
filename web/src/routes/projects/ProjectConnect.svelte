<script lang="ts">
  // Tab Connect an agent: the project's MCP endpoint, the commands to connect a client, the optional editor hook, and
  // the member's own connection credentials (a new one's secret is shown once).
  import {
    Badge,
    Button,
    CopyButton,
    Dialog,
    Empty,
    Field,
    Secret,
    Skeleton,
    Status,
    Time,
    confirmAction,
    toast,
  } from '@webmcp-kit/ui';
  import { tick } from 'svelte';
  import { api } from '../../lib/session';
  import { all, iso, problemField, problemText, type Credential, type Project } from './project';

  let { project }: { project: Project } = $props();

  let publicURL = $state('');
  async function loadMe() {
    try {
      const me = await api.get<{ public_url?: string }>('/me');
      publicURL = (me.public_url ?? '').replace(/\/+$/, '');
    } catch {
      // keep the page's own origin
    }
    if (!publicURL) publicURL = window.location.origin;
  }
  void loadMe();

  const slug = $derived(encodeURIComponent(project.slug));
  const endpoint = $derived(`${publicURL}/p/${slug}/mcp`);
  const browserCmd = $derived(`claude mcp add --transport http codeatlas ${endpoint}`);
  const tokenCmd = $derived(`${browserCmd} --header "Authorization: Bearer $CODEATLAS_TOKEN"`);
  const hookURL = $derived(`${publicURL}/api/v1/hook/p/${slug}/file`);
  const hookEnv = $derived(`CODEATLAS_HOOK_URL=${hookURL}\nCODEATLAS_TOKEN=<a connection credential>`);

  let credentials = $state<Credential[] | null>(null);
  let listError = $state('');
  async function loadCredentials() {
    try {
      credentials = await all<Credential>((p) => api.get(p), `/projects/${project.id}/credentials`);
      listError = '';
    } catch (e) {
      listError = problemText(e);
    }
  }
  void loadCredentials();

  function stateOf(c: Credential): 'active' | 'revoked' | 'expired' {
    if (c.revoked_at !== null) return 'revoked';
    if (c.active === false || c.expires_at <= Date.now()) return 'expired';
    return 'active';
  }

  // New credential dialog.
  let creating = $state(false);
  let label = $state('');
  let days = $state<number | null>(90);
  let formError = $state('');
  let field = $state('');
  let busy = $state(false);
  /** The one-time secret of the credential just issued; cleared by Done. */
  let fresh = $state<{ label: string; secret: string } | null>(null);
  let notice: HTMLElement | undefined = $state();

  function openNew() {
    label = '';
    days = 90;
    formError = '';
    field = '';
    creating = true;
  }

  async function create(e?: SubmitEvent) {
    e?.preventDefault();
    busy = true;
    formError = '';
    field = '';
    try {
      const c = await api.post<Credential & { secret: string }>(`/projects/${project.id}/credentials`, {
        label: label.trim(),
        days: typeof days === 'number' && Number.isFinite(days) ? days : undefined,
      });
      creating = false;
      fresh = { label: c.label, secret: c.secret };
      await loadCredentials();
      await tick();
      notice?.scrollIntoView?.({ block: 'nearest' });
    } catch (err) {
      formError = problemText(err);
      field = problemField(err);
    } finally {
      busy = false;
    }
  }

  async function revoke(c: Credential) {
    const ok = await confirmAction({
      title: 'Revoke credential',
      question: 'Revoke {}?',
      object: c.label,
      consequence: 'Agents and editor hooks that use it lose access immediately. This cannot be undone.',
      severity: 'danger',
      confirm: 'Revoke',
      icon: 'ban',
    });
    if (!ok) return;
    try {
      await api.del(`/credentials/${c.id}`);
      toast(`${c.label} was revoked.`);
      await loadCredentials();
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }
</script>

<div class="stack-lg">
  <section class="stack" aria-labelledby="endpoint-heading">
    <h2 id="endpoint-heading">Connect an agent</h2>
    <p class="muted">An agent connected to this project searches exactly its libraries, with your rights.</p>
    {#if publicURL}
      <div class="stack-sm">
        <h3>Endpoint</h3>
        <div class="copy-block">
          <pre class="mono">{endpoint}</pre>
          <CopyButton text={endpoint} label="Copy" title="Copy the endpoint address" />
        </div>
      </div>
      <div class="stack-sm">
        <h3>Clients that sign in through the browser</h3>
        <div class="copy-block">
          <pre class="mono">{browserCmd}</pre>
          <CopyButton text={browserCmd} label="Copy" title="Copy the command" />
        </div>
      </div>
      <div class="stack-sm">
        <h3>With a connection credential</h3>
        <p class="muted">
          For clients without a browser: put a connection credential (below) in the environment variable
          CODEATLAS_TOKEN.
        </p>
        <div class="copy-block">
          <pre class="mono">{tokenCmd}</pre>
          <CopyButton text={tokenCmd} label="Copy" title="Copy the command with a credential" />
        </div>
      </div>
    {:else}
      <Skeleton kind="text" count={3} label="Loading the addresses…" />
    {/if}
  </section>

  <section class="stack" aria-labelledby="hook-heading">
    <h2 id="hook-heading">Editor hook (optional)</h2>
    <p class="muted">
      The hook sends each file your agent writes to the project's working copy and reports problems back to the agent.
      It needs two environment variables; CODEATLAS_TOKEN is a connection credential.
    </p>
    {#if publicURL}
      <div class="copy-block">
        <pre class="mono">{hookEnv}</pre>
        <CopyButton text={hookEnv} label="Copy" title="Copy the environment variables" />
      </div>
    {/if}
    <div class="row">
      <Button icon="download" href="/hook/codeatlas-hook.sh" download="codeatlas-hook.sh">codeatlas-hook.sh</Button>
      <Button icon="download" href="/hook/codeatlas-hook.ps1" download="codeatlas-hook.ps1">codeatlas-hook.ps1</Button>
    </div>
  </section>

  {#if project.memory_block}
    <section class="stack" aria-labelledby="memory-heading">
      <h2 id="memory-heading">Rules for the agent's memory file</h2>
      <p class="muted">
        A connected agent receives the rules on every connect and offers to save this block in its memory file
        (CLAUDE.md, AGENTS.md or what the client loads at the start of a session). You can also paste it in by hand.
        It holds the rules only, version {project.memory_block.version}; an agent replaces an older block when you
        agree.
      </p>
      <div class="copy-block">
        <pre class="mono">{project.memory_block.text}</pre>
        <CopyButton text={project.memory_block.text} label="Copy" title="Copy the rules block" />
      </div>
    </section>
  {/if}

  <section class="stack" aria-labelledby="credentials-heading">
    <div class="section-head">
      <h2 id="credentials-heading">Your connection credentials</h2>
      {#if credentials && credentials.length > 0}
        <Button icon="plus" variant="primary" onclick={openNew}>New credential</Button>
      {/if}
    </div>
    {#if fresh}
      <div bind:this={notice}>
        <Secret
          secret={fresh.secret}
          copyLabel="Copy credential"
          copyTitle="Copy the new credential"
          ondone={() => (fresh = null)}
        >
          New connection credential <strong>{fresh.label}</strong> for {project.name}.
        </Secret>
      </div>
    {/if}
    {#if listError}
      <Status>{listError}</Status>
    {:else if credentials === null}
      <Skeleton kind="rows" count={2} label="Loading credentials…" />
    {:else if credentials.length === 0}
      <Empty>
        You have no connection credentials yet. Clients that sign in through the browser need none.
        {#snippet action()}<Button icon="plus" variant="primary" onclick={openNew}>New credential</Button>{/snippet}
      </Empty>
    {:else}
      <div class="table-wrap">
        <table class="table table-stack">
          <caption class="sr-only">Your connection credentials</caption>
          <thead>
            <tr>
              <th scope="col">Label</th>
              <th scope="col">Created</th>
              <th scope="col">Expires</th>
              <th scope="col">Last used</th>
              <th scope="col">State</th>
              <th scope="col"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each credentials as c (c.id)}
              {@const s = stateOf(c)}
              <tr>
                <td data-label="Label"><strong>{c.label}</strong> <span class="muted mono">…{c.hint}</span></td>
                <td data-label="Created"><Time iso={iso(c.created_at)} /></td>
                <td data-label="Expires">
                  {#if s === 'revoked'}<span class="muted" title="Revoked: it no longer expires">—</span>{:else}<Time
                      iso={iso(c.expires_at)}
                      mode={s === 'active' ? 'until' : 'relative'}
                    />{/if}
                </td>
                <td data-label="Last used">
                  {#if c.last_used_at !== null}<Time iso={iso(c.last_used_at)} />{:else}<span class="muted">
                      never
                    </span>{/if}
                </td>
                <td data-label="State">
                  {#if s === 'active'}<Badge tone="success" icon="circle-check">Active</Badge>
                  {:else if s === 'revoked'}<Badge tone="danger" icon="ban">Revoked</Badge>
                  {:else}<Badge tone="warning" icon="history">Expired</Badge>{/if}
                </td>
                <td class="actions">
                  {#if s === 'active'}
                    <Button
                      icon="ban"
                      size="sm"
                      variant="danger"
                      aria-label="Revoke {c.label}"
                      onclick={() => revoke(c)}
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
</div>

{#if creating}
  <Dialog open title="New credential" size="sm" onclose={() => (creating = false)}>
    <form id="new-credential" class="stack" onsubmit={create}>
      <Field
        label="Label"
        help="Where you use it, for example laptop."
        error={field === 'label' ? formError : undefined}
      >
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            autocomplete="off"
            bind:value={label}
          />
        {/snippet}
      </Field>
      <Field label="Lifetime in days" help="1 to 365 days." error={field === 'days' ? formError : undefined}>
        {#snippet children(f)}
          <input
            class="input input-narrow"
            type="number"
            min="1"
            max="365"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={days}
          />
        {/snippet}
      </Field>
      {#if formError && field !== 'label' && field !== 'days'}<Status>{formError}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (creating = false)}>Cancel</Button>
      <Button icon="key-round" variant="primary" type="submit" form="new-credential" disabled={busy}>Create</Button>
    {/snippet}
  </Dialog>
{/if}
