<script lang="ts">
  // Entry (FR-034, FR-035, FR-037): one type or member in full (`?fqn=`), in the active view, with the side panel of
  // Browse and the notes on the name. Notes and agent-written descriptions are hints, never facts about the code.
  import { Badge, Breadcrumb, Button, CopyButton, Empty, PageHead, Skeleton, Status, Tag, href } from '@webmcp-kit/ui';
  import EntryNotes from '../../atlas/EntryNotes.svelte';
  import ExploreHead from '../../atlas/ExploreHead.svelte';
  import HintLabel from '../../atlas/HintLabel.svelte';
  import PackageTree from '../../atlas/PackageTree.svelte';
  import Signature from '../../atlas/Signature.svelte';
  import {
    aliasOf,
    browseHref,
    entryHref,
    historyHref,
    memberName,
    packageOf,
    problemText,
    stripDeprecated,
    typeOf,
    type ScopeView,
    type ToolError,
    type TreePackage,
  } from '../../atlas/explore';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import { withView } from '../../lib/view.svelte';

  interface TypeOutline {
    fqn: string;
    kind: string;
    declaration: string;
    library: string;
    language?: string;
    in_versions?: string;
    import: string;
    doc: string;
    location: string;
    deprecated?: boolean | string;
    constructors: string[];
    static_methods: string[];
    instance_methods: string[];
    fields: string[];
    nested_types: string[];
    known_subtypes: string[];
    annotated_declarations?: { fqn: string; kind: string; location: string }[];
    example_declaration?: string;
  }
  interface Overload {
    fqn: string;
    kind: string;
    signature: string;
    library: string;
    language?: string;
    in_versions?: string;
    import?: string;
    call_as?: string;
    doc: string;
    location: string;
    modifiers?: string;
    throws?: string[] | null;
    deprecated?: boolean | string;
    source?: string;
    summary?: string;
    used_in_codebase?: number;
    usage_examples?: { file: string; line: number; enclosing: string; snippet: string }[];
  }
  interface MemberDetail {
    fqn: string;
    overloads: Overload[];
  }
  interface NotFound extends ToolError {
    scope?: string | string[];
    history?: { library: string; signature: string; in_versions: string }[];
  }
  type Answer = (TypeOutline & ToolError) | (MemberDetail & ToolError);

  let { query }: PageProps = $props();
  const fqn = $derived(new URLSearchParams(query).get('fqn')?.trim() ?? '');

  let entry = $state<Answer | null>(null);
  let missing = $state<NotFound | null>(null);
  let error = $state('');
  let loaded = $state(false);
  let scope = $state<ScopeView | null>(null);
  let packages = $state<TreePackage[]>([]);
  let notesKey = $state(0);

  const outline = $derived(entry && 'declaration' in entry ? (entry as TypeOutline) : null);
  const member = $derived(entry && 'overloads' in entry ? (entry as MemberDetail) : null);
  const libraryLabel = $derived(outline?.library ?? member?.overloads[0]?.library ?? '');
  const library = $derived(aliasOf(libraryLabel));
  const typeName = $derived(typeOf(fqn));
  const simple = (name: string) => name.split(/[.#]/).at(-1) ?? name;

  async function loadPanel(lib: string) {
    try {
      const [s, t] = await Promise.all([
        api.get<ScopeView>(withView('/scope')),
        api.get<{ packages: TreePackage[] }>(withView('/tree', { library: lib })),
      ]);
      scope = s;
      packages = t.packages;
    } catch {
      // the panel is a help; the entry stands without it
    }
  }

  async function load() {
    error = '';
    missing = null;
    if (!fqn) {
      loaded = true;
      return;
    }
    try {
      const a = await api.get<Answer & NotFound>(withView('/entry', { fqn }));
      if (a.error) {
        entry = null;
        missing = a;
      } else {
        entry = a;
        notesKey++;
        void loadPanel(aliasOf(('declaration' in a ? a.library : a.overloads[0]?.library) ?? ''));
      }
    } catch (e) {
      error = problemText(e);
    } finally {
      loaded = true;
    }
  }
  void load();

  const crumbs = $derived.by(() => {
    const items: { label: string; href?: string; mono?: boolean }[] = [{ label: 'Browse', href: browseHref(library) }];
    const pkg = packageOf(fqn);
    if (pkg) items.push({ label: pkg, href: browseHref(library, pkg), mono: true });
    if (fqn.includes('#')) items.push({ label: simple(typeName), href: entryHref(typeName), mono: true });
    items.push({ label: simple(fqn), mono: true });
    return items;
  });

  const memberLists = $derived(
    outline
      ? ([
          ['Static methods', outline.static_methods],
          ['Instance methods', outline.instance_methods],
          ['Fields', outline.fields],
        ] as const)
      : [],
  );
  const typeLists = $derived(
    outline
      ? ([
          ['Nested types', outline.nested_types],
          ['Known subtypes', outline.known_subtypes],
        ] as const)
      : [],
  );
</script>

<ExploreHead current="entry" onview={() => void load()} />

{#if !fqn}
  <PageHead title="Entry" />
  <Empty>
    Choose a type in Browse or a result of Search to see it here.
    {#snippet action()}<Button icon="book-open" href={browseHref()}>Browse the packages</Button>{/snippet}
  </Empty>
{:else}
  <Breadcrumb items={crumbs} />
  <PageHead title={fqn} mono>
    {#snippet badges()}
      {#if outline}<Tag>{outline.kind}</Tag>{:else if member}<Tag>{member.overloads[0]?.kind}</Tag>{/if}
      {#if outline?.deprecated}<Badge tone="warning" icon="triangle-alert">deprecated</Badge>{/if}
    {/snippet}
    {#snippet actions()}
      <Button icon="history" href={historyHref(fqn)}>History across releases</Button>
    {/snippet}
  </PageHead>

  <div class="page-body">
    {#if !loaded}
      <Skeleton kind="text" count={8} label="Loading the entry…" />
    {:else if error}
      <Status>{error}</Status>
      <Button icon="library" href={href('libraries')}>Back to libraries</Button>
    {:else if missing}
      <div class="stack">
        <Status kind="warning">{missing.error}{missing.hint ? `. ${missing.hint}` : ''}</Status>
        {#if missing.history?.length}
          <section class="stack-sm" aria-labelledby="elsewhere">
            <h2 id="elsewhere">Where it exists</h2>
            <ul class="list">
              {#each missing.history as h, i (i)}
                <li>
                  <Tag icon="library">{h.library}</Tag> <code>{h.signature}</code>
                  <span class="muted">in {h.in_versions}</span>
                </li>
              {/each}
            </ul>
          </section>
        {/if}
        <Empty>
          The name is not in this view. Look for it in the packages, or choose another view above.
          {#snippet action()}<Button icon="book-open" href={browseHref()}>Browse the packages</Button>{/snippet}
        </Empty>
      </div>
    {:else if entry}
      <div class="cols-2">
        <aside aria-label="Library tree">
          <PackageTree libraries={scope?.libraries ?? []} {library} {packages} current={typeName} />
        </aside>
        <div class="stack-lg">
          {#if outline}
            <section class="stack-sm" aria-label="Declaration">
              <pre><code>{outline.declaration}</code></pre>
              <dl class="row">
                <dt class="muted">Release</dt>
                <dd><Tag icon="library">{outline.library}</Tag></dd>
                {#if outline.language}<dt class="muted">Language</dt>
                  <dd>{outline.language}</dd>{/if}
                <dt class="muted">File</dt>
                <dd class="mono">{outline.location}</dd>
                {#if outline.in_versions}<dt class="muted">In releases</dt>
                  <dd>{outline.in_versions}</dd>{/if}
                {#if typeof outline.deprecated === 'string'}<dt class="muted">Deprecated</dt>
                  <dd>{outline.deprecated}</dd>{/if}
              </dl>
              <div class="copy-block">
                <pre><code>{outline.import}</code></pre>
                <CopyButton text={outline.import} label="Copy import" />
              </div>
            </section>
            <section class="stack-sm" aria-labelledby="doc-h">
              <h2 id="doc-h">Documentation</h2>
              {#if outline.doc}<p class="reading">{outline.doc}</p>{:else}<p class="muted">No documentation.</p>{/if}
            </section>
            {#if outline.constructors.length}
              <section class="stack-sm" aria-labelledby="ctor-h">
                <h2 id="ctor-h">Constructors ({outline.constructors.length})</h2>
                <ul class="list">
                  {#each outline.constructors as c (c)}
                    {@const s = stripDeprecated(c)}
                    <li><Signature signature={s.signature} deprecated={s.deprecated} /></li>
                  {/each}
                </ul>
              </section>
            {/if}
            {#each memberLists as [title, lines] (title)}
              {#if lines.length}
                <section class="stack-sm" aria-label={title}>
                  <h2>{title} ({lines.length})</h2>
                  <ul class="list">
                    {#each lines as line (line)}
                      {@const s = stripDeprecated(line)}
                      <li>
                        <Signature
                          signature={s.signature}
                          deprecated={s.deprecated}
                          fqn={`${outline.fqn}#${memberName(s.signature)}`}
                        />
                      </li>
                    {/each}
                  </ul>
                </section>
              {/if}
            {/each}
            {#each typeLists as [title, names] (title)}
              {#if names.length}
                <section class="stack-sm" aria-label={title}>
                  <h2>{title} ({names.length})</h2>
                  <ul class="list">
                    {#each names as n (n)}<li><a class="mono" href={entryHref(n)}>{n}</a></li>{/each}
                  </ul>
                </section>
              {/if}
            {/each}
            {#if outline.annotated_declarations?.length}
              <section class="stack-sm" aria-labelledby="annotated-h">
                <h2 id="annotated-h">Declarations using it ({outline.annotated_declarations.length})</h2>
                <ul class="list">
                  {#each outline.annotated_declarations as d (d.fqn + d.location)}
                    <li>
                      <a class="mono" href={entryHref(d.fqn)}>{d.fqn}</a>
                      <span class="muted">{d.kind}, {d.location}</span>
                    </li>
                  {/each}
                </ul>
              </section>
            {/if}
            {#if outline.example_declaration}
              <section class="stack-sm" aria-labelledby="example-h">
                <h2 id="example-h">Example declaration</h2>
                <pre><code>{outline.example_declaration}</code></pre>
              </section>
            {/if}
          {:else if member}
            {#each member.overloads as o, i (i)}
              <section class="stack-sm" aria-label={member.overloads.length > 1 ? `Overload ${i + 1}` : 'Declaration'}>
                {#if member.overloads.length > 1}<h2>Overload {i + 1}</h2>{/if}
                <pre><code>{o.signature}</code></pre>
                <dl class="row">
                  <dt class="muted">Release</dt>
                  <dd><Tag icon="library">{o.library}</Tag></dd>
                  {#if o.language}<dt class="muted">Language</dt>
                    <dd>{o.language}</dd>{/if}
                  <dt class="muted">File</dt>
                  <dd class="mono">{o.location}</dd>
                  {#if o.in_versions}<dt class="muted">In releases</dt>
                    <dd>{o.in_versions}</dd>{/if}
                  {#if o.call_as}<dt class="muted">Call as</dt>
                    <dd class="mono">{o.call_as}</dd>{/if}
                  {#if o.throws?.length}<dt class="muted">Throws</dt>
                    <dd class="mono">{o.throws.join(', ')}</dd>{/if}
                  {#if o.used_in_codebase !== undefined}<dt class="muted">Uses in indexed code</dt>
                    <dd class="num">{o.used_in_codebase}</dd>{/if}
                  {#if o.deprecated}
                    <dt class="muted">Deprecation</dt>
                    <dd>
                      <Badge tone="warning" icon="triangle-alert">deprecated</Badge>{typeof o.deprecated === 'string'
                        ? ` ${o.deprecated}`
                        : ''}
                    </dd>
                  {/if}
                </dl>
                {#if o.import}
                  <div class="copy-block">
                    <pre><code>{o.import}</code></pre>
                    <CopyButton text={o.import} label="Copy import" />
                  </div>
                {/if}
                <h3>Documentation</h3>
                {#if o.doc}<p class="reading">{o.doc}</p>{:else}<p class="muted">No documentation.</p>{/if}
                {#if o.summary}
                  <div class="notice stack-sm">
                    <HintLabel source="agent" />
                    <p>{o.summary}</p>
                  </div>
                {/if}
                {#if o.source}
                  <h3>Source</h3>
                  <pre><code>{o.source}</code></pre>
                {/if}
                {#if o.usage_examples?.length}
                  <h3>Usage in the indexed code</h3>
                  <ul class="list">
                    {#each o.usage_examples as u, j (j)}
                      <li class="stack-sm">
                        <span class="muted mono">{u.file}:{u.line}{u.enclosing ? `, in ${u.enclosing}` : ''}</span>
                        <pre><code>{u.snippet}</code></pre>
                      </li>
                    {/each}
                  </ul>
                {/if}
              </section>
            {/each}
          {/if}
          {#key notesKey}
            <EntryNotes fqn={entry.fqn} {library} />
          {/key}
        </div>
      </div>
    {/if}
  </div>
{/if}
