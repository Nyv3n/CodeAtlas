<script lang="ts">
  // Tab Outcomes: what came of the member's own searches in this project. The numbers (how often a search ended in
  // reuse, how often a strong result was the one used, which channels found what was used) and the rejections: the
  // searches that ended in new code although they had strong or related results, for a person to review.
  import { Badge, Empty, Skeleton, Status, Time } from '@webmcp-kit/ui';
  import { api } from '../../lib/session';
  import { problemText, type Outcomes, type Project } from './project';

  let { project }: { project: Project } = $props();

  let data = $state<Outcomes | null>(null);
  let error = $state('');
  async function load() {
    try {
      data = await api.get<Outcomes>(`/projects/${project.id}/outcomes`);
      error = '';
    } catch (e) {
      error = problemText(e);
    }
  }
  void load();

  const percent = (v: number | null) => (v === null ? '–' : `${Math.round(v * 1000) / 10} %`);
  const iso = (ms: number) => new Date(ms).toISOString();
  const tone = (m: string) => (m === 'strong' ? 'success' : 'info');
  const channelNames: Record<string, string> = {
    code: 'code',
    query_code: 'query to code',
    description: 'description',
    keyword: 'keyword',
    signature: 'signature',
  };
  const channels = (c: Record<string, unknown> | undefined) =>
    Object.keys(c ?? {})
      .map((k) => channelNames[k] ?? k)
      .join(', ');
  const byChannel = $derived(
    Object.entries(data?.used_by_channel ?? {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])),
  );
</script>

<div class="stack-lg">
  <section class="stack" aria-labelledby="outcomes-heading">
    <h2 id="outcomes-heading">What came of your searches</h2>
    <p class="muted">
      When your agent writes a file after a search, the search is linked to what came of it: the new code calls one
      of the results (used), or a new method answers the search (created). Only your own searches in this project
      are counted. Searches with a known outcome are kept
      {data ? `${data.retention_days} days` : 'longer than the request history'}.
    </p>
    {#if error}
      <Status>{error}</Status>
    {:else if !data}
      <Skeleton kind="rows" count={4} label="Loading the outcomes…" />
    {:else if data.searches === 0}
      <Empty>No search has a known outcome yet. Outcomes appear once your agent writes a file after searching.</Empty>
    {:else}
      <dl class="row-lg">
        <div class="stack-sm">
          <dt class="muted">Searches with a known outcome</dt>
          <dd><strong class="num">{data.searches}</strong></dd>
        </div>
        <div class="stack-sm">
          <dt class="muted">Ended in reuse</dt>
          <dd><strong class="num">{data.used}</strong> <span class="muted num">({percent(data.reuse_rate)})</span></dd>
        </div>
        <div class="stack-sm">
          <dt class="muted">Ended in new code</dt>
          <dd><strong class="num">{data.created}</strong></dd>
        </div>
        <div class="stack-sm">
          <dt class="muted">Strong result shown and used</dt>
          <dd>
            <strong class="num">{data.strong_used} of {data.strong_shown}</strong>
            <span class="muted num">({percent(data.strong_used_share)})</span>
          </dd>
        </div>
        <div class="stack-sm">
          <dt class="muted">Used results opened first</dt>
          <dd><strong class="num">{data.used_read_first} of {data.used}</strong></dd>
        </div>
        <div class="stack-sm">
          <dt class="muted">Passed-over results opened / not opened</dt>
          <dd><strong class="num">{data.rejected_read} / {data.rejected_unread}</strong></dd>
        </div>
      </dl>
      {#if byChannel.length > 0}
        <div class="table-wrap">
          <table class="table">
            <caption class="sr-only">Used results by the channel that found them</caption>
            <thead><tr><th scope="col">Channel</th><th scope="col" class="num">Used results it had ranked</th></tr></thead>
            <tbody>
              {#each byChannel as [name, n] (name)}
                <tr><th scope="row">{channelNames[name] ?? name}</th><td class="num">{n}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    {/if}
  </section>

  {#if data && data.searches > 0}
    <section class="stack" aria-labelledby="rejections-heading">
      <h2 id="rejections-heading">Rejections to review</h2>
      <p class="muted">
        Searches that ended in new code although a result was labelled strong or related. Each one is a wrong label
        or a duplicate; only a look at the case tells which. The newest {data.rejections.length === 1 ? 'one' : 'ones'}
        come first.
      </p>
      {#if data.rejections.length === 0}
        <Empty>No search ended in new code while a strong or related result was on offer.</Empty>
      {:else}
        {#each data.rejections as r, i (r.at + ':' + i)}
          <article class="panel stack-sm">
            <div class="row">
              <Time iso={iso(r.at)} />
              <span>{r.query || r.sketch}</span>
            </div>
            {#if r.query && r.sketch}<div class="mono muted">{r.sketch}</div>{/if}
            <div>Written instead: <span class="mono">{r.created}</span></div>
            <div class="table-wrap">
              <table class="table table-stack">
                <caption class="sr-only">Results that were passed over</caption>
                <thead>
                  <tr>
                    <th scope="col" class="num">Rank</th>
                    <th scope="col">Passed-over result</th>
                    <th scope="col">Label</th>
                    <th scope="col">Matched in</th>
                    <th scope="col">Opened first</th>
                  </tr>
                </thead>
                <tbody>
                  {#each r.rejected as x (x.fqn + x.rank)}
                    <tr>
                      <td data-label="Rank" class="num">{x.rank}</td>
                      <td data-label="Passed-over result">
                        <span class="mono">{x.fqn}</span>
                        {#if x.library}<span class="muted"> {x.library}</span>{/if}
                      </td>
                      <td data-label="Label"><Badge tone={tone(x.match)}>{x.match}</Badge></td>
                      <td data-label="Matched in">{channels(x.channels) || '–'}</td>
                      <td data-label="Opened first">{x.read ? 'yes' : 'no'}</td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          </article>
        {/each}
      {/if}
    </section>
  {/if}
</div>
