<script lang="ts">
  // Project detail: an agent's scope and how to connect agents. The owner sees four tabs and edits; a member it is
  // shared with sees Libraries and Connect an agent and may leave. The tab is part of the address (?tab=).
  import { Button, Empty, PageHead, Skeleton, Tabs, confirmAction, href, hrefQuery, toast } from '@webmcp-kit/ui';
  import type { IconName } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';
  import { api, session } from '../../lib/session';
  import ProjectConnect from './ProjectConnect.svelte';
  import ProjectLibraries from './ProjectLibraries.svelte';
  import ProjectOutcomes from './ProjectOutcomes.svelte';
  import ProjectSettings from './ProjectSettings.svelte';
  import ProjectSharing from './ProjectSharing.svelte';
  import { languageLabel, notFound, problemText, type Project } from './project';

  let { params, query }: PageProps = $props();

  const id = $derived(params.id ?? '');
  let project = $state<Project | null>(null);
  let failed = $state('');

  async function load() {
    try {
      project = await api.get<Project>(`/projects/${encodeURIComponent(id)}`);
    } catch (e) {
      failed = notFound(e) ? 'No project with this id is visible to you.' : problemText(e);
    }
  }
  void load();

  const allTabs: { id: string; label: string; icon: IconName; owner: boolean }[] = [
    { id: 'libraries', label: 'Libraries', icon: 'library', owner: false },
    { id: 'sharing', label: 'Sharing', icon: 'users', owner: true },
    { id: 'connect', label: 'Connect an agent', icon: 'bot', owner: false },
    { id: 'outcomes', label: 'Outcomes', icon: 'chart-column', owner: false },
    { id: 'settings', label: 'Settings', icon: 'settings', owner: true },
  ];
  const tabs = $derived(
    allTabs
      .filter((t) => !t.owner || project?.mine)
      .map((t) => ({ id: t.id, label: t.label, icon: t.icon, href: hrefQuery(['projects', id], { tab: t.id }) })),
  );
  const asked = $derived(new URLSearchParams(query).get('tab') ?? 'libraries');
  const tab = $derived(tabs.some((t) => t.id === asked) ? asked : 'libraries');

  function changed(p: Project) {
    project = p;
  }

  async function leave() {
    const p = project;
    const me = session.account;
    if (!p || !me) return;
    const ok = await confirmAction({
      title: 'Leave project',
      question: 'Leave {}?',
      object: p.name,
      consequence: `You lose access to the project and your connection credentials for it stop working. Only ${p.owner.name} can share it with you again.`,
      severity: 'warning',
      confirm: 'Leave',
      icon: 'log-out',
    });
    if (!ok) return;
    try {
      await api.del(`/projects/${p.id}/members/${me.id}`);
      toast(`You left ${p.name}.`);
      window.location.hash = href('projects');
    } catch (e) {
      toast(problemText(e), 'error');
    }
  }
</script>

{#if failed}
  <PageHead title="Not available" />
  <div class="page-body">
    <Empty>
      {failed}
      {#snippet action()}<Button icon="library" href={href()}>Back to libraries</Button>{/snippet}
    </Empty>
  </div>
{:else if !project}
  <Skeleton kind="rows" count={4} label="Loading the project…" />
{:else}
  <PageHead title={project.name} back={{ href: href('projects'), label: 'Projects' }}>
    {#snippet lead()}
      {languageLabel(project!.language, project!.language_version)} · owner {project!.mine
        ? 'you'
        : project!.owner.name}
      · {project!.has_workspace ? 'you have a working copy' : 'no working copy'}
    {/snippet}
    {#snippet actions()}
      {#if !project!.mine}<Button icon="log-out" onclick={leave}>Leave project</Button>{/if}
    {/snippet}
  </PageHead>
  <Tabs label="Project sections" selected={tab} items={tabs} />
  <div class="page-body">
    {#if tab === 'libraries'}
      <ProjectLibraries {project} onchange={changed} />
    {:else if tab === 'sharing'}
      <ProjectSharing {project} onchange={changed} onreload={load} />
    {:else if tab === 'connect'}
      <ProjectConnect {project} />
    {:else if tab === 'outcomes'}
      <ProjectOutcomes {project} />
    {:else if tab === 'settings'}
      <ProjectSettings {project} onchange={changed} />
    {/if}
  </div>
{/if}
