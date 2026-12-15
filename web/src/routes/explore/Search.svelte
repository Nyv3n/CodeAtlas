<script lang="ts">
  // Search (FR-031, FR-032): the agents' search for a person, in the active view, with each result's ranking
  // explained: its rank in every ranker and the factors that changed its score. Changing the view searches again.
  import { Badge, Button, Empty, Field, Icon, PageHead, Skeleton, Status, Tag } from '@webmcp-kit/ui';
  import { untrack } from 'svelte';
  import ExploreHead from '../../atlas/ExploreHead.svelte';
  import {
    browseHref,
    entryHref,
    marked,
    problemText,
    projectBody,
    words,
    type ScopeView,
    type ToolError,
  } from '../../atlas/explore';
  import type { PageProps } from '../../lib/page';
  import VersionPicker from '../../atlas/VersionPicker.svelte';
  import { languageLabel } from '../../atlas/languages.svelte';
  import { api } from '../../lib/session';
  import { withView } from '../../lib/view.svelte';

  interface Result {
    fqn: string;
    kind: string;
    signature: string;
    doc: string;
    library: string;
    match?: string;
    channels?: Record<string, string>;
    similarity?: number;
    score?: number;
    in_versions?: string;
    deprecated?: boolean | string;
  }
  interface Explain {
    fqn: string;
    ranks: Record<string, number>;
    factors: Record<string, number>;
    rrf: number;
    final: number;
  }
  interface Answer extends ToolError {
    results: Result[];
    explain: Explain[];
    best_similarity: number | null;
    nothing_similar: boolean;
  }

  let props: PageProps = $props();
  $effect(() => void props);

  const kinds = [
    'type',
    'class',
    'interface',
    'enum',
    'record',
    'annotation',
    'struct',
    'constructor',
    'method',
    'field',
  ];

  let scope = $state<ScopeView | null>(null);
  let query = $state('');
  let code = $state('');
  let signature = $state('');
  let kind = $state('');
  let chosen = $state<string[]>([]);
  let language = $state('');
  let languageVersion = $state('');

  let answer = $state<Answer | null>(null);
  let asked = $state<string[]>([]);
  let error = $state('');
  let busy = $state(false);
  let searched = false;

  const languages = $derived([...new Set((scope?.libraries ?? []).map((l) => l.language).filter(Boolean))].sort());
  // The versions offered are those of the chosen language, else the view's (a project's) language.
  const versionLanguage = $derived(language || scope?.language || (languages.length === 1 ? languages[0] : '') || '');

  async function loadScope() {
    try {
      scope = await api.get<ScopeView>(withView('/scope'));
      const names = new Set(scope.libraries.map((l) => l.name));
      chosen = chosen.filter((c) => names.has(c));
    } catch (e) {
      error = problemText(e);
    }
  }
  void loadScope();

  async function run() {
    busy = true;
    error = '';
    const body: Record<string, unknown> = { query: query.trim(), ...projectBody() };
    if (code.trim()) body.code = code;
    if (signature.trim()) body.signature = signature.trim();
    if (kind) body.kind = kind;
    if (chosen.length) body.libraries = [...chosen];
    if (language) body.language = language;
    if (languageVersion) body.language_version = languageVersion;
    try {
      const a = await api.post<Answer>('/search', body);
      if (a.error) {
        error = a.error;
        answer = null;
      } else {
        answer = a;
        asked = words(query);
      }
      searched = true;
    } catch (e) {
      error = problemText(e);
      answer = null;
    } finally {
      busy = false;
    }
  }

  function submit(e: SubmitEvent) {
    e.preventDefault();
    void run();
  }

  function onview() {
    void loadScope();
    if (searched) void run();
  }

  // Choices apply at once once a search has run; typed text waits for Search or Enter, because every search is
  // recorded in the member's request history and the usage counts (a search per pause would record half sentences).
  function again() {
    if (searched) void run();
  }

  function toggleLibrary(name: string, on: boolean) {
    chosen = on ? [...chosen, name] : chosen.filter((c) => c !== name);
    again();
  }

  // The version picker sets its value from typing too; a changed version is a choice.
  let lastVersion = '';
  $effect(() => {
    const v = languageVersion;
    if (v === lastVersion) return;
    lastVersion = v;
    untrack(again);
  });

  // The channels that gave a result a strong or related label, in the words of the page.
  const channelNames: Record<string, string> = {
    code: 'code',
    query_code: 'query to code',
    description: 'description',
  };
  const matchedIn = (c: Record<string, string> | undefined) =>
    Object.entries(c ?? {})
      .map(([name, label]) => `${channelNames[name] ?? name} (${label})`)
      .join(', ');

  const tone = (m: string | undefined) =>
    m === 'strong' ? 'success' : m === 'related' ? 'info' : m === 'weak' ? 'warning' : 'neutral';
</script>

<ExploreHead current="search" {onview} />
<PageHead title="Search">
  {#snippet lead()}Find code in the libraries of the view, the way agents do, and see why each result ranks where it
    does.{/snippet}
</PageHead>

<div class="page-body stack-lg">
  <form class="stack" role="search" onsubmit={submit}>
    <Field label="What are you looking for?" help="Words, a name or a sentence, e.g. colour codes in chat text.">
      {#snippet children(f)}
        <input class="input" type="search" id={f.id} aria-describedby={f.describedby} bind:value={query} />
      {/snippet}
    </Field>
    <details class="collapse">
      <summary>More options<Icon name="chevron-down" /></summary>
      <div class="collapse-body form-grid">
        <Field label="Code sketch" help="Optional code you would write; it is matched by meaning.">
          {#snippet children(f)}
            <textarea class="input mono" rows="4" id={f.id} aria-describedby={f.describedby} bind:value={code}
            ></textarea>
          {/snippet}
        </Field>
        <Field label="Signature shape" help="Optional, e.g. (String) -> Text">
          {#snippet children(f)}
            <input class="input mono" id={f.id} aria-describedby={f.describedby} bind:value={signature} />
          {/snippet}
        </Field>
        <Field label="Kind">
          {#snippet children(f)}
            <select class="input" id={f.id} aria-describedby={f.describedby} bind:value={kind} onchange={again}>
              <option value="">Any</option>
              {#each kinds as k (k)}<option value={k}>{k === 'type' ? 'any type' : k}</option>{/each}
            </select>
          {/snippet}
        </Field>
        <Field label="Language">
          {#snippet children(f)}
            <select class="input" id={f.id} aria-describedby={f.describedby} bind:value={language} onchange={again}>
              <option value="">Any</option>
              {#each languages as l (l)}<option value={l}>{languageLabel(l)}</option>{/each}
            </select>
          {/snippet}
        </Field>
        <Field
          label="Language version"
          help="Releases built for a newer version are left out; a pinned one that needs a newer version is marked."
        >
          {#snippet children(f)}
            <VersionPicker
              id={f.id}
              describedby={f.describedby}
              language={versionLanguage}
              placeholder={scope?.language_version ? `The view's (${scope.language_version})` : 'Any'}
              bind:value={languageVersion}
            />
          {/snippet}
        </Field>
        {#if scope && scope.libraries.length}
          <fieldset class="chips">
            <legend>Libraries</legend>
            {#each scope.libraries as l (l.name)}
              <label class="chip">
                <input
                  type="checkbox"
                  checked={chosen.includes(l.name)}
                  onchange={(e) => toggleLibrary(l.name, e.currentTarget.checked)}
                />{l.name}
              </label>
            {/each}
          </fieldset>
        {/if}
      </div>
    </details>
    <div class="form-actions">
      <Button icon="search" type="submit" variant="primary" disabled={busy}>Search</Button>
    </div>
    {#if error}<Status>{error}</Status>{/if}
  </form>

  {#if busy && !answer}
    <Skeleton kind="rows" count={5} label="Searching…" />
  {:else if answer}
    {#if answer.results.length === 0}
      <Empty>
        No results. Try other words or fewer options, or look through the packages.
        {#snippet action()}<Button icon="book-open" href={browseHref()}>Browse</Button>{/snippet}
      </Empty>
    {:else}
      {#if answer.nothing_similar}
        <Status kind="warning">
          Nothing similar: even the best result is only a weak match{answer.best_similarity !== null
            ? ` (similarity ${answer.best_similarity})`
            : ''}. What you look for may not be in this view.
        </Status>
      {/if}
      <section class="stack" aria-label="Results">
        {#each answer.results as r, i (r.fqn + i)}
          {@const x =
            answer.explain[i]?.fqn === r.fqn ? answer.explain[i] : answer.explain.find((e) => e.fqn === r.fqn)}
          <article class="panel stack-sm">
            <div class="row">
              <Tag>#{i + 1}</Tag>
              <a href={entryHref(r.fqn)}>
                <code>
                  {#each marked(r.signature, asked) as p, j (j)}{#if p.hit}<mark>
                        {p.text}
                      </mark>{:else}{p.text}{/if}{/each}
                </code>
              </a>
              {#if r.deprecated}<Badge tone="warning" icon="triangle-alert">deprecated</Badge>{/if}
            </div>
            <div class="mono muted">{r.fqn}</div>
            <p>
              {#if r.doc}{#each marked(r.doc, asked) as p, j (j)}{#if p.hit}<mark>
                      {p.text}
                    </mark>{:else}{p.text}{/if}{/each}
              {:else}<span class="muted">No documentation.</span>{/if}
            </p>
            <dl class="row">
              {#if r.match}<dt class="muted">Match</dt>
                <dd><Badge tone={tone(r.match)}>{r.match}</Badge></dd>{/if}
              {#if matchedIn(r.channels)}<dt class="muted">Matched in</dt>
                <dd>{matchedIn(r.channels)}</dd>{/if}
              {#if r.similarity !== undefined}<dt class="muted">Similarity</dt>
                <dd class="num">{r.similarity}</dd>{/if}
              <dt class="muted">Library</dt>
              <dd><Tag icon="library">{r.library}</Tag></dd>
              <dt class="muted">Kind</dt>
              <dd>{r.kind}</dd>
            </dl>
            {#if x}
              <details class="collapse">
                <summary>Why this rank<Icon name="chevron-down" /></summary>
                <div class="collapse-body stack-sm">
                  <p>Fused score {x.rrf}, final score {x.final}</p>
                  <div class="cols-2">
                    <div class="table-wrap">
                      <table class="table">
                        <caption class="sr-only">Rank in each channel</caption>
                        <thead><tr><th scope="col">Channel</th><th scope="col">Rank</th></tr></thead>
                        <tbody>
                          {#each Object.entries(x.ranks) as [k, v] (k)}<tr>
                              <th scope="row">{channelNames[k] ?? k}</th><td class="num">{v}</td>
                            </tr>{/each}
                        </tbody>
                      </table>
                    </div>
                    <div class="table-wrap">
                      <table class="table">
                        <caption class="sr-only">Factors that changed the score</caption>
                        <thead><tr><th scope="col">Factor</th><th scope="col">Multiplier</th></tr></thead>
                        <tbody>
                          {#each Object.entries(x.factors) as [k, v] (k)}<tr>
                              <th scope="row">{k}</th><td class="num">{v}</td>
                            </tr>{:else}
                            <tr><td colspan="2" class="muted">No factor changed the score.</td></tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                  </div>
                </div>
              </details>
            {/if}
          </article>
        {/each}
      </section>
    {/if}
  {/if}
</div>
