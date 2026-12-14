<script lang="ts">
  // Administration: how much the service is used. Counts only: no queries, arguments or results of members.
  import { Button, Empty, Field, PageHead, Skeleton, Tag, Time, errorText } from '@webmcp-kit/ui';
  import { href, hrefQuery } from '@webmcp-kit/ui/lib/router';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';

  interface MemberUsage {
    email: string;
    requests: number;
    searches: number;
    nothing_similar: number;
    errors: number;
    avg_ms: number;
    last_at: number | null;
  }
  interface ToolUsage {
    tool: string;
    channel: string;
    requests: number;
    avg_ms: number;
    max_ms: number;
  }
  interface Usage {
    days: number;
    totals: Record<string, number>;
    members: MemberUsage[];
    tools: ToolUsage[];
  }

  let { query }: PageProps = $props();

  const choices = [1, 7, 14, 30, 60, 90];
  // svelte-ignore state_referenced_locally
  const asked = Number(new URLSearchParams(query).get('days'));
  const days = Number.isInteger(asked) && asked >= 1 && asked <= 90 ? asked : 7;
  const options = [...new Set([...choices, days])].sort((a, b) => a - b);

  const totalLabels: [string, string][] = [
    ['members', 'Members'],
    ['libraries', 'Libraries'],
    ['releases', 'Releases'],
    ['entries', 'Indexed entries'],
    ['projects', 'Projects'],
  ];

  let usage = $state<Usage | null>(null);
  let error = $state('');

  async function load() {
    try {
      usage = await api.get<Usage>(`/admin/usage?days=${days}`);
    } catch (e) {
      error = errorText(e);
    }
  }
  void load();

  function choose(e: Event) {
    const v = (e.currentTarget as HTMLSelectElement).value;
    window.location.hash = hrefQuery(['admin', 'usage'], { days: v });
  }

  const iso = (ms: number) => new Date(ms).toISOString();
  const fmt = (ms: number) => `${Math.round(ms * 10) / 10} ms`;
</script>

<PageHead title="Usage">
  {#snippet lead()}Request counts per member and per tool. What members asked stays in their own history.{/snippet}
</PageHead>
<div class="page-body stack-lg">
  <form class="form-inline" onsubmit={(e) => e.preventDefault()}>
    <Field label="Period in days">
      {#snippet children(f)}
        <select class="input" id={f.id} value={String(days)} onchange={choose}>
          {#each options as d (d)}<option value={String(d)}>{d === 1 ? 'Last day' : `Last ${d} days`}</option>{/each}
        </select>
      {/snippet}
    </Field>
  </form>

  {#if error}
    <Empty>
      Not available: {error}
      {#snippet action()}<Button icon="library" href={href()}>Back to libraries</Button>{/snippet}
    </Empty>
  {:else if !usage}
    <Skeleton kind="rows" count={6} label="Loading the usage…" />
  {:else}
    <section class="stack-sm" aria-labelledby="totals-heading">
      <h2 id="totals-heading">Totals</h2>
      <dl class="row-lg">
        {#each totalLabels as [key, label] (key)}
          {#if usage.totals[key] !== undefined}
            <div class="stack-sm">
              <dt class="muted">{label}</dt>
              <dd><strong class="num">{usage.totals[key]}</strong></dd>
            </div>
          {/if}
        {/each}
      </dl>
    </section>

    <section class="stack-sm" aria-labelledby="members-heading">
      <h2 id="members-heading">Per member</h2>
      {#if usage.members.length === 0}
        <Empty>No requests in this period.</Empty>
      {:else}
        <div class="table-wrap">
          <table class="table table-stack">
            <caption class="sr-only">Requests per member, last {usage.days} days</caption>
            <thead>
              <tr>
                <th scope="col">Member</th>
                <th scope="col" class="num">Requests</th>
                <th scope="col" class="num">Searches</th>
                <th scope="col" class="num">Nothing similar</th>
                <th scope="col" class="num">Errors</th>
                <th scope="col" class="num">Average</th>
                <th scope="col">Last activity</th>
              </tr>
            </thead>
            <tbody>
              {#each usage.members as m (m.email)}
                <tr>
                  <td data-label="Member">{m.email}</td>
                  <td data-label="Requests" class="num">{m.requests}</td>
                  <td data-label="Searches" class="num">{m.searches}</td>
                  <td data-label="Nothing similar" class="num">{m.nothing_similar}</td>
                  <td data-label="Errors" class="num">{m.errors}</td>
                  <td data-label="Average" class="num nowrap">{fmt(m.avg_ms)}</td>
                  <td data-label="Last activity" class="nowrap">
                    {#if m.last_at}<Time iso={iso(m.last_at)} />{:else}–{/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>

    <section class="stack-sm" aria-labelledby="tools-heading">
      <h2 id="tools-heading">Per tool and channel</h2>
      {#if usage.tools.length === 0}
        <Empty>No requests in this period.</Empty>
      {:else}
        <div class="table-wrap">
          <table class="table table-stack">
            <caption class="sr-only">Requests per tool and channel, last {usage.days} days</caption>
            <thead>
              <tr>
                <th scope="col">Tool</th>
                <th scope="col">Channel</th>
                <th scope="col" class="num">Requests</th>
                <th scope="col" class="num">Average</th>
                <th scope="col" class="num">Slowest</th>
              </tr>
            </thead>
            <tbody>
              {#each usage.tools as t (`${t.tool}/${t.channel}`)}
                <tr>
                  <td data-label="Tool"><code>{t.tool}</code></td>
                  <td data-label="Channel"><Tag>{t.channel}</Tag></td>
                  <td data-label="Requests" class="num">{t.requests}</td>
                  <td data-label="Average" class="num nowrap">{fmt(t.avg_ms)}</td>
                  <td data-label="Slowest" class="num nowrap">{fmt(t.max_ms)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>
  {/if}
</div>
