<script lang="ts">
  // Library detail: summary, the last indexing job and the tabs Releases, Index a release, Access and Manage
  // (docs/gui-spec.md "Library detail"). The tab is part of the address (?tab=); a tab the member may not see falls
  // back to Releases.
  import {
    Badge,
    Button,
    Empty,
    PageHead,
    Skeleton,
    Status,
    Tabs,
    Tag,
    href,
    hrefQuery,
    toast,
    type IconName,
  } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import AccessTab from './AccessTab.svelte';
  import IndexTab from './IndexTab.svelte';
  import JobLine from './JobLine.svelte';
  import { accessLabel, languageLabel, problemText, type LibraryView } from './library';
  import ManageTab from './ManageTab.svelte';
  import ReleasesTab from './ReleasesTab.svelte';

  let { params, query }: PageProps = $props();

  const id = $derived(Number(params.id));
  let lib = $state<LibraryView | null>(null);
  let loaded = $state(false);
  let loadError = $state('');

  async function load() {
    try {
      if (!Number.isInteger(id) || id <= 0) throw new Error('No library with this id is visible to you.');
      lib = await api.get<LibraryView>(`/libraries/${id}`);
      loadError = '';
    } catch (e) {
      if (!lib) loadError = problemText(e);
      else toast(problemText(e), 'error');
    } finally {
      loaded = true;
    }
  }
  void load();

  const tabs = $derived.by(() => {
    if (!lib) return [];
    const t = (tab: string, label: string, icon: IconName) => ({
      id: tab,
      label,
      icon,
      href: hrefQuery(['libraries', String(lib?.id)], { tab }),
    });
    const items = [t('releases', 'Releases', 'tag')];
    // managers who may not index (administrators of a global library) still link the repository here
    if (lib.can_maintain || lib.can_manage) items.push(t('index', 'Index a release', 'upload'));
    if (lib.can_manage) items.push(t('access', 'Access', 'users'), t('manage', 'Manage', 'settings'));
    return items;
  });
  const asked = $derived(new URLSearchParams(query).get('tab') ?? 'releases');
  const tab = $derived(tabs.some((t) => t.id === asked) ? asked : 'releases');
</script>

{#if !loaded}
  <Skeleton kind="rows" count={4} label="Loading the library…" />
{:else if !lib}
  <PageHead title="Not available" />
  <Empty>
    {loadError}
    {#snippet action()}<Button icon="library" href={href('libraries')}>Back to libraries</Button>{/snippet}
  </Empty>
{:else}
  {@const l = lib}
  <div class="page-body">
    {#snippet badges()}
      <Tag icon="code" title="Language">{languageLabel(l.language)}</Tag>
      <Badge icon={l.visibility === 'global' ? 'radio' : 'lock'} title="Visibility">{l.visibility}</Badge>
    {/snippet}
    {#snippet lead()}Owned by <strong>{l.owner.email}</strong>; your access:
      <strong>{accessLabel(l.access)}</strong>{/snippet}
    <PageHead title={l.name} {badges} {lead} back={{ href: href('libraries'), label: 'Libraries' }} />
    <JobLine library={l.id} onfinish={() => void load()} />
    {#if l.docs && l.docs.undocumented > 0}
      <Status kind="warning">
        {l.docs.undocumented} of {l.docs.entries} methods, constructors and types have no description (no documentation
        comment and none submitted). A search by description cannot find them; they are found by their code, keywords
        and signature only.
      </Status>
    {/if}
    {#if tabs.length > 1}<Tabs label="Library sections" selected={tab} items={tabs} />{/if}
    {#if tab === 'index'}
      <IndexTab lib={l} reload={load} />
    {:else if tab === 'access'}
      <AccessTab lib={l} />
    {:else if tab === 'manage'}
      <ManageTab lib={l} reload={load} />
    {:else}
      <ReleasesTab lib={l} reload={load} />
    {/if}
  </div>
{/if}
