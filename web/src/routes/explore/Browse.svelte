<script lang="ts">
  // Browse (FR-037, FR-038): the packages and types of the view's libraries. The address holds the library and the
  // package (`?library=&package=`); the side panel is shared with Entry. Changing the view loads everything again.
  import { Badge, Button, Empty, PageHead, Skeleton, Status, href } from '@webmcp-kit/ui';
  import ExploreHead from '../../atlas/ExploreHead.svelte';
  import PackageTree from '../../atlas/PackageTree.svelte';
  import { browseHref, entryHref, problemText, type ScopeView, type TreePackage } from '../../atlas/explore';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import { withView } from '../../lib/view.svelte';

  let { query }: PageProps = $props();
  const q = $derived(new URLSearchParams(query));
  const library = $derived(q.get('library') ?? '');
  const pkg = $derived(q.get('package') ?? '');

  let scope = $state<ScopeView | null>(null);
  let packages = $state<TreePackage[]>([]);
  let loaded = $state(false);
  let error = $state('');

  async function load() {
    error = '';
    try {
      const [s, t] = await Promise.all([
        api.get<ScopeView>(withView('/scope')),
        api.get<{ packages: TreePackage[] }>(withView('/tree', { library })),
      ]);
      scope = s;
      packages = t.packages;
    } catch (e) {
      error = problemText(e);
    } finally {
      loaded = true;
    }
  }
  void load();

  const chosen = $derived(packages.filter((p) => p.package === pkg));
  const types = $derived(chosen.flatMap((p) => p.types.map((t) => ({ ...t, library: p.library }))));
</script>

<ExploreHead current="browse" onview={() => void load()} />
<PageHead title="Browse">
  {#snippet lead()}Walk the packages and types of the libraries in the view.{/snippet}
</PageHead>

<div class="page-body">
  {#if !loaded}
    <Skeleton kind="rows" count={6} label="Loading the packages…" />
  {:else if error}
    <Status>{error}</Status>
  {:else if scope && scope.libraries.length === 0}
    <Empty>
      There is no library you can read in this view.
      {#snippet action()}<Button icon="library" href={href('libraries')}>Go to libraries</Button>{/snippet}
    </Empty>
  {:else}
    <div class="cols-2">
      <aside aria-label="Library tree">
        <PackageTree libraries={scope?.libraries ?? []} {library} {packages} openPackage={pkg} />
      </aside>
      <div class="stack">
        {#if packages.length === 0}
          <Empty>
            Nothing is indexed in {library ? library : 'this view'} yet.
            {#snippet action()}<Button icon="library" href={href('libraries')}>Go to libraries</Button>{/snippet}
          </Empty>
        {:else if pkg}
          <div class="section-head">
            <h2 class="mono">{pkg}</h2>
            <Button icon="folder-tree" variant="link" href={browseHref(library)}>All packages</Button>
          </div>
          {#if types.length === 0}
            <Empty>
              There is no package {pkg} here.
              {#snippet action()}<Button icon="folder-tree" href={browseHref(library)}>All packages</Button>{/snippet}
            </Empty>
          {:else}
            <div class="table-wrap">
              <table class="table table-stack">
                <caption class="sr-only">Types of {pkg}</caption>
                <thead>
                  <tr>
                    <th scope="col">Type</th>
                    <th scope="col">Kind</th>
                    <th scope="col">Members</th>
                    <th scope="col">Release</th>
                    <th scope="col">Deprecation</th>
                  </tr>
                </thead>
                <tbody>
                  {#each types as t (t.library + t.fqn)}
                    <tr>
                      <td data-label="Type"><a class="mono" href={entryHref(t.fqn)}>{t.name}</a></td>
                      <td data-label="Kind">{t.kind}</td>
                      <td data-label="Members" class="num">{t.members}</td>
                      <td data-label="Release" class="mono">{t.library}</td>
                      <td data-label="Deprecation">
                        {#if t.deprecated}<Badge tone="warning" icon="triangle-alert">deprecated</Badge>{:else}<span
                            class="muted"
                          >
                            no
                          </span>{/if}
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/if}
        {:else}
          <div class="table-wrap">
            <table class="table table-stack">
              <caption class="sr-only">Packages</caption>
              <thead>
                <tr>
                  <th scope="col">Package</th>
                  <th scope="col">Types</th>
                  <th scope="col">Release</th>
                </tr>
              </thead>
              <tbody>
                {#each packages as p (p.library + ' ' + p.package)}
                  <tr>
                    <td data-label="Package"><a class="mono" href={browseHref(library, p.package)}>{p.package}</a></td>
                    <td data-label="Types" class="num">{p.types.length}</td>
                    <td data-label="Release" class="mono">{p.library}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</div>
