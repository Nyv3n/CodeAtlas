<script lang="ts">
  // The member's own request history, newest first; older pages by cursor. Also for administrators: own only.
  import { Badge, Empty, Pager, Skeleton, Status, Tag, Time, errorText } from '@webmcp-kit/ui';
  import { api } from '../../lib/session';

  interface Request {
    id: number;
    at: number;
    channel: string;
    project: string | null;
    tool: string;
    query: string;
    verdict: string | null;
    error: string | null;
    best_similarity: number | null;
    ms: number;
  }

  const PAGE = 200;

  let items = $state<Request[]>([]);
  let cursor = $state<string | null>(null);
  let loaded = $state(false);
  let busy = $state(false);
  let error = $state('');

  async function load(more = false) {
    busy = true;
    error = '';
    try {
      const q = new URLSearchParams({ limit: String(PAGE) });
      if (more && cursor) q.set('cursor', cursor);
      const page = await api.get<{ items: Request[]; next_cursor: string | null }>(`/requests?${q}`);
      const seen = new Set(items.map((r) => r.id));
      items = more ? [...items, ...page.items.filter((r) => !seen.has(r.id))] : page.items;
      cursor = page.next_cursor || null;
    } catch (e) {
      error = errorText(e);
    } finally {
      loaded = true;
      busy = false;
    }
  }
  void load();

  const iso = (ms: number) => new Date(ms).toISOString();
</script>

<section class="stack" aria-labelledby="requests-heading">
  <h2 id="requests-heading">My requests</h2>
  <p class="muted">What you and your agents asked, newest first. Only you see your history, administrators included.</p>
  {#if error}<Status>{error}</Status>{/if}
  {#if !loaded}
    <Skeleton kind="rows" count={6} label="Loading your requests…" />
  {:else if items.length === 0 && !error}
    <Empty>No requests yet. Searches, checks and lookups by you or your agents appear here.</Empty>
  {:else if items.length > 0}
    <div class="table-wrap">
      <table class="table table-stack">
        <caption class="sr-only">My requests, newest first</caption>
        <thead>
          <tr>
            <th scope="col">Time</th>
            <th scope="col">Channel</th>
            <th scope="col">Project</th>
            <th scope="col">Tool</th>
            <th scope="col">Query</th>
            <th scope="col">Outcome</th>
            <th scope="col" class="num">Best similarity</th>
            <th scope="col" class="num">Duration</th>
          </tr>
        </thead>
        <tbody>
          {#each items as r (r.id)}
            <tr>
              <td data-label="Time" class="nowrap"><Time iso={iso(r.at)} /></td>
              <td data-label="Channel"><Tag>{r.channel}</Tag></td>
              <td data-label="Project">{r.project ?? '–'}</td>
              <td data-label="Tool"><code>{r.tool}</code></td>
              <td data-label="Query"><code>{r.query}</code></td>
              <td data-label="Outcome">
                {#if r.error}<Badge tone="danger" icon="circle-alert">error</Badge> <span class="muted">{r.error}</span>
                {:else if r.verdict}<Badge>{r.verdict}</Badge>{/if}
              </td>
              <td data-label="Best similarity" class="num">
                {r.best_similarity === null ? '–' : r.best_similarity.toFixed(2)}
              </td>
              <td data-label="Duration" class="num nowrap">{r.ms} ms</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if cursor}<Pager what="requests" {busy} onclick={() => load(true)} />{/if}
  {/if}
</section>
