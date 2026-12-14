<script lang="ts">
  // Administration: the only Git hosts the server may fetch repositories from.
  import {
    ApiError,
    Badge,
    Button,
    Dialog,
    Empty,
    Field,
    PageHead,
    Skeleton,
    Status,
    Tag,
    Time,
    confirmAction,
    errorText,
    toast,
  } from '@webmcp-kit/ui';
  import { href } from '@webmcp-kit/ui/lib/router';
  import type { PageProps } from '../../lib/page';

  import { api } from '../../lib/session';

  let props: PageProps = $props();
  $effect(() => void props);

  interface Host {
    host: string;
    platform: string;
    internal: boolean;
    added_at: number;
  }

  const platforms: { id: string; label: string }[] = [
    { id: 'github', label: 'GitHub' },
    { id: 'gitlab', label: 'GitLab' },
    { id: 'gitea', label: 'Gitea / Forgejo' },
  ];
  const platformLabel = (id: string) => platforms.find((p) => p.id === id)?.label ?? id;

  let hosts = $state<Host[] | null>(null);
  let loadError = $state('');

  let adding = $state(false);
  let host = $state('');
  let platform = $state('github');
  let internal = $state(false);
  let fieldErrors = $state<Record<string, string>>({});
  let formError = $state('');
  let busy = $state(false);

  const iso = (ms: number) => new Date(ms).toISOString();

  async function load() {
    try {
      hosts = (await api.get<{ items: Host[] }>('/admin/source-hosts')).items;
      loadError = '';
    } catch (e) {
      loadError = errorText(e);
    }
  }
  void load();

  function openAdd() {
    host = '';
    platform = 'github';
    internal = false;
    fieldErrors = {};
    formError = '';
    adding = true;
  }

  async function add(e?: SubmitEvent) {
    e?.preventDefault();
    busy = true;
    fieldErrors = {};
    formError = '';
    try {
      const made = await api.post<Host>('/admin/source-hosts', { host: host.trim(), platform, internal });
      adding = false;
      toast(`${made.host} is permitted.`);
      await load();
    } catch (err) {
      const field = err instanceof ApiError ? err.problem?.field : undefined;
      if (field === 'host' || field === 'platform') fieldErrors = { [field]: errorText(err) };
      else formError = errorText(err);
    } finally {
      busy = false;
    }
  }

  async function remove(h: Host) {
    const ok = await confirmAction({
      title: 'Remove host',
      question: 'Remove {} from the permitted hosts?',
      object: h.host,
      consequence: 'Libraries linked to repositories there can no longer fetch until it is permitted again.',
      severity: 'danger',
      confirm: 'Remove',
      icon: 'trash-2',
    });
    if (!ok) return;
    try {
      await api.del(`/admin/source-hosts/${encodeURIComponent(h.host)}`);
      toast(`${h.host} was removed.`);
      await load();
    } catch (err) {
      toast(errorText(err), 'error');
    }
  }
</script>

<PageHead title="Source hosts">
  {#snippet lead()}The only hosts the server may fetch linked repositories from.{/snippet}
  {#snippet actions()}<Button icon="plus" variant="primary" onclick={openAdd}>Permit host</Button>{/snippet}
</PageHead>
<div class="page-body stack">
  {#if loadError}
    <Empty>
      Not available: {loadError}
      {#snippet action()}<Button icon="library" href={href()}>Back to libraries</Button>{/snippet}
    </Empty>
  {:else if !hosts}
    <Skeleton kind="rows" count={3} label="Loading the hosts…" />
  {:else if hosts.length === 0}
    <Empty>
      No host is permitted yet, so no library can be linked to a repository.
      {#snippet action()}<Button icon="plus" onclick={openAdd}>Permit host</Button>{/snippet}
    </Empty>
  {:else}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">Permitted hosts</caption>
        <thead>
          <tr>
            <th scope="col">Host</th>
            <th scope="col">Platform</th>
            <th scope="col">Network</th>
            <th scope="col">Added</th>
            <th scope="col"><span class="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {#each hosts as h (h.host)}
            <tr>
              <td data-label="Host"><code>{h.host}</code></td>
              <td data-label="Platform">{platformLabel(h.platform)}</td>
              <td data-label="Network">
                {#if h.internal}<Badge tone="warning" icon="shield">Internal network</Badge>{:else}<Tag>
                    Public
                  </Tag>{/if}
              </td>
              <td data-label="Added" class="nowrap"><Time iso={iso(h.added_at)} /></td>
              <td class="actions">
                <Button
                  icon="trash-2"
                  size="sm"
                  variant="danger"
                  aria-label="Remove {h.host}"
                  onclick={() => remove(h)}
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
</div>

{#if adding}
  <Dialog open title="Permit a host" onclose={() => (adding = false)}>
    <form id="permit-host" class="stack" onsubmit={add}>
      <Field label="Host" help="A domain name such as github.com: no scheme, path or port." error={fieldErrors.host}>
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            autocomplete="off"
            spellcheck="false"
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={host}
          />
        {/snippet}
      </Field>
      <Field label="Platform" error={fieldErrors.platform}>
        {#snippet children(f)}
          <select
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            bind:value={platform}
          >
            {#each platforms as p (p.id)}<option value={p.id}>{p.label}</option>{/each}
          </select>
        {/snippet}
      </Field>
      <Field label="On the internal network" help="Allows addresses in private ranges, for this host only.">
        {#snippet children(f)}
          <input class="check" type="checkbox" id={f.id} aria-describedby={f.describedby} bind:checked={internal} />
        {/snippet}
      </Field>
      {#if formError}<Status>{formError}</Status>{/if}
    </form>
    {#snippet actions()}
      <Button icon="x" onclick={() => (adding = false)}>Cancel</Button>
      <Button icon="plus" variant="primary" type="submit" form="permit-host" disabled={busy}>Permit</Button>
    {/snippet}
  </Dialog>
{/if}
