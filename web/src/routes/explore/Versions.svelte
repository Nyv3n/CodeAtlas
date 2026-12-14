<script lang="ts">
  // Versions: what changed between two releases of a library (`?tab=compare&library=&from=&to=`) and where one name
  // exists across releases (`?tab=history&fqn=`). Both apply live (choices at once, the name after a pause in typing
  // or on Enter) and are kept in the address without rebuilding the page, so a result survives reload and can be
  // shared; Entry links here pre-filled. Changing the view loads the result again.
  import { untrack } from 'svelte';
  import { Badge, Button, Empty, Field, PageHead, Skeleton, Status, Tabs, Tag, href, hrefQuery } from '@webmcp-kit/ui';
  import ExploreHead from '../../atlas/ExploreHead.svelte';
  import { browseHref, entryHref, problemText, type ScopeView, type ToolError } from '../../atlas/explore';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import { withView } from '../../lib/view.svelte';

  interface Diff extends ToolError {
    library: string;
    from: string;
    to: string;
    summary: { added: number; removed: number; changed: number; newly_deprecated: number };
    added: string[];
    removed: string[];
    changed: { fqn: string; changed: string[]; from?: string; to?: string }[];
    newly_deprecated: { fqn: string; reason: string }[];
    signature_changed_same_name: string[];
    language_version?: { from: string | null; to: string | null };
  }
  interface Place {
    library: string;
    signature: string;
    in_versions: string;
    deprecated?: boolean | string;
  }

  let { query }: PageProps = $props();
  const q = $derived(new URLSearchParams(query));
  const tab = $derived(q.get('tab') === 'history' ? 'history' : 'compare');
  const tabs = [
    {
      id: 'compare',
      label: 'Compare two releases',
      icon: 'git-compare' as const,
      href: hrefQuery(['explore', 'versions'], { tab: 'compare' }),
    },
    {
      id: 'history',
      label: 'History of one name',
      icon: 'history' as const,
      href: hrefQuery(['explore', 'versions'], { tab: 'history' }),
    },
  ];

  // The form starts from the address (the page is created anew when the address changes).
  const initial = new URLSearchParams(untrack(() => query));
  let library = $state(initial.get('library') ?? '');
  let from = $state(initial.get('from') ?? '');
  let to = $state(initial.get('to') ?? '');
  let fqn = $state(initial.get('fqn') ?? '');

  let scope = $state<ScopeView | null>(null);
  let diff = $state<Diff | null>(null);
  let places = $state<Place[] | null>(null);
  let error = $state('');
  let busy = $state(false);

  const withReleases = $derived((scope?.libraries ?? []).filter((l) => l.versions.length > 0));
  const releases = $derived(withReleases.find((l) => l.name === library)?.versions.map((v) => v.version) ?? []);

  /** split parses "fqn  signature" lines of the diff. */
  function split(line: string): { fqn: string; signature: string } {
    const i = line.indexOf('  ');
    return i < 0 ? { fqn: line, signature: '' } : { fqn: line.slice(0, i), signature: line.slice(i + 2) };
  }

  // A later request wins: an answer to an older one is dropped.
  let seq = 0;

  async function load() {
    const mine = ++seq;
    error = '';
    busy = true;
    try {
      if (tab === 'compare') {
        const [s, d] = await Promise.all([
          api.get<ScopeView>(withView('/scope')),
          library && from && to ? api.get<Diff>(withView('/diff', { library, from, to })) : Promise.resolve(null),
        ]);
        if (mine !== seq) return;
        scope = s;
        if (d?.error) error = d.error;
        else diff = d;
      } else {
        const name = fqn.trim();
        if (name) {
          const h = await api.get<{ history?: Place[] } & ToolError>(withView('/history', { fqn: name }));
          if (mine !== seq) return;
          if (h.error) error = h.error;
          else places = h.history ?? [];
        } else places = null;
      }
    } catch (e) {
      if (mine === seq) error = problemText(e);
    } finally {
      if (mine === seq) busy = false;
    }
  }
  void load();

  /** remember keeps the current choice in the address without rebuilding the page (no hashchange). */
  function remember(params: Record<string, string>) {
    history.replaceState(history.state, '', hrefQuery(['explore', 'versions'], params));
  }

  function compareNow() {
    remember({ tab: 'compare', library, from, to });
    if (library && from && to) void load();
  }

  function chooseLibrary(e: Event) {
    library = (e.currentTarget as HTMLSelectElement).value;
    const vs = withReleases.find((l) => l.name === library)?.versions.map((v) => v.version) ?? [];
    from = vs.length > 1 ? (vs.at(-2) ?? '') : (vs[0] ?? '');
    to = vs.at(-1) ?? '';
    compareNow();
  }

  // The name is looked up 250 ms after the last keystroke, or at once on Enter.
  let timer: ReturnType<typeof setTimeout> | undefined;
  function lookUpNow() {
    clearTimeout(timer);
    remember({ tab: 'history', fqn: fqn.trim() });
    if (fqn.trim()) void load();
    else {
      seq++;
      places = null;
      error = '';
      busy = false;
    }
  }
  function typed() {
    clearTimeout(timer);
    timer = setTimeout(lookUpNow, 250);
  }
  $effect(() => () => clearTimeout(timer));

  const nothing = $derived(
    diff !== null &&
      diff.summary.added + diff.summary.removed + diff.summary.changed + diff.summary.newly_deprecated === 0,
  );
</script>

<ExploreHead current="versions" onview={() => void load()} />
<PageHead title="Versions">
  {#snippet lead()}See what changed between two releases, or where one name exists.{/snippet}
</PageHead>
<Tabs label="Versions" selected={tab} items={tabs} />

<div class="page-body stack-lg">
  {#if tab === 'compare'}
    {#if scope && withReleases.length === 0}
      <Empty>
        There is no library with a release in this view.
        {#snippet action()}<Button icon="library" href={href('libraries')}>Go to libraries</Button>{/snippet}
      </Empty>
    {:else}
      <form class="form-inline" aria-label="Compare two releases" onsubmit={(e) => e.preventDefault()}>
        <Field label="Library">
          {#snippet children(f)}
            <select class="input" id={f.id} aria-describedby={f.describedby} value={library} onchange={chooseLibrary}>
              <option value="" disabled>Choose a library</option>
              {#each withReleases as l (l.name)}<option value={l.name}>{l.name}</option>{/each}
            </select>
          {/snippet}
        </Field>
        <Field label="From">
          {#snippet children(f)}
            <select
              class="input"
              id={f.id}
              aria-describedby={f.describedby}
              bind:value={from}
              onchange={compareNow}
              disabled={!releases.length}
            >
              {#each releases as v (v)}<option value={v}>{v}</option>{/each}
            </select>
          {/snippet}
        </Field>
        <Field label="To">
          {#snippet children(f)}
            <select
              class="input"
              id={f.id}
              aria-describedby={f.describedby}
              bind:value={to}
              onchange={compareNow}
              disabled={!releases.length}
            >
              {#each releases as v (v)}<option value={v}>{v}</option>{/each}
            </select>
          {/snippet}
        </Field>
      </form>
    {/if}
    {#if error}<Status>{error}</Status>{/if}
    {#if busy}
      <Skeleton kind="rows" count={4} label="Comparing…" />
    {:else if diff}
      <section class="stack" aria-labelledby="diff-h">
        <h2 id="diff-h"><span class="mono">{diff.library} {diff.from}</span> to <span class="mono">{diff.to}</span></h2>
        <div class="row">
          <Tag>{diff.summary.removed} removed</Tag>
          <Tag>{diff.summary.added} added</Tag>
          <Tag>{diff.summary.newly_deprecated} newly deprecated</Tag>
          <Tag>{diff.summary.changed} changed</Tag>
        </div>
        {#if diff.language_version}
          <p>Language version: {diff.language_version.from ?? 'unknown'} to {diff.language_version.to ?? 'unknown'}</p>
        {/if}
        {#if nothing}
          <Empty>
            There are no differences in the public API between these releases.
            {#snippet action()}<Button icon="book-open" href={browseHref(diff?.library ?? '')}>
                Browse the packages
              </Button>{/snippet}
          </Empty>
        {:else}
          {#each [{ title: 'Removed', lines: diff.removed }, { title: 'Added', lines: diff.added }] as { title, lines } (title)}
            {#if lines.length}
              <section class="stack-sm" aria-label={title}>
                <h3>{title} ({lines.length})</h3>
                <ul class="list">
                  {#each lines as line (line)}
                    {@const x = split(line)}
                    <li class="stack-sm">
                      <span class="mono">{x.fqn}</span>{#if x.signature}<code>{x.signature}</code>{/if}
                    </li>
                  {/each}
                </ul>
              </section>
            {/if}
          {/each}
          {#if diff.signature_changed_same_name.length}
            <p class="muted">
              Same name, other parameters (removed and added again):
              {#each diff.signature_changed_same_name as n, i (n)}{i ? ', ' : ''}<span class="mono">{n}</span>{/each}
            </p>
          {/if}
          {#if diff.newly_deprecated.length}
            <section class="stack-sm" aria-labelledby="dep-h">
              <h3 id="dep-h">Newly deprecated ({diff.newly_deprecated.length})</h3>
              <ul class="list">
                {#each diff.newly_deprecated as d (d.fqn)}
                  <li>
                    <a class="mono" href={entryHref(d.fqn)}>{d.fqn}</a>{#if d.reason}
                      <span class="muted">{d.reason}</span>{/if}
                  </li>
                {/each}
              </ul>
            </section>
          {/if}
          {#if diff.changed.length}
            <section class="stack-sm" aria-labelledby="chg-h">
              <h3 id="chg-h">Changed ({diff.changed.length})</h3>
              <ul class="list">
                {#each diff.changed as c (c.fqn)}
                  <li class="stack-sm">
                    <span>
                      <a class="mono" href={entryHref(c.fqn)}>{c.fqn}</a>
                      <span class="muted">{c.changed.join(', ')}</span>
                    </span>
                    {#if c.from && c.to && c.from !== c.to}
                      <code>{c.from}</code>
                      <code>{c.to}</code>
                    {/if}
                  </li>
                {/each}
              </ul>
            </section>
          {/if}
        {/if}
      </section>
    {/if}
  {:else}
    <form class="form-inline" role="search" onsubmit={(e) => e.preventDefault()}>
      <Field label="Full name" help="e.g. com.demo.text.TextUtils#colorize; looked up as you type.">
        {#snippet children(f)}
          <input
            class="input mono"
            type="search"
            id={f.id}
            aria-describedby={f.describedby}
            autocomplete="off"
            bind:value={fqn}
            oninput={typed}
            onkeydown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                lookUpNow();
              }
            }}
          />
        {/snippet}
      </Field>
    </form>
    {#if error}<Status>{error}</Status>{/if}
    {#if busy}
      <Skeleton kind="rows" count={3} label="Loading the history…" />
    {:else if places}
      {#if places.length === 0}
        <Empty>
          This name is not found in any release of the view.
          {#snippet action()}<Button icon="book-open" href={browseHref()}>Browse the packages</Button>{/snippet}
        </Empty>
      {:else}
        <div class="table-wrap">
          <table class="table table-stack">
            <caption class="sr-only">Where the name exists</caption>
            <thead>
              <tr>
                <th scope="col">Library</th>
                <th scope="col">Signature</th>
                <th scope="col">Releases</th>
                <th scope="col">Deprecation</th>
              </tr>
            </thead>
            <tbody>
              {#each places as p, i (i)}
                <tr>
                  <td data-label="Library">{p.library}</td>
                  <td data-label="Signature"><code>{p.signature}</code></td>
                  <td data-label="Releases">{p.in_versions}</td>
                  <td data-label="Deprecation">
                    {#if p.deprecated}<Badge tone="warning" icon="triangle-alert">
                        deprecated
                      </Badge>{typeof p.deprecated === 'string' ? ` ${p.deprecated}` : ''}
                    {:else}<span class="muted">no</span>{/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    {/if}
  {/if}
</div>
