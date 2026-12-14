<script lang="ts">
  // Account: the member's own agents, indexing tokens and request history, one tab each (`?tab=`).
  import { AgentsList, PageHead, Tabs } from '@webmcp-kit/ui';
  import { hrefQuery } from '@webmcp-kit/ui/lib/router';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';
  import Requests from './Requests.svelte';
  import Tokens from './Tokens.svelte';

  let { query }: PageProps = $props();

  const tabs = [
    { id: 'agents', label: 'Agents', icon: 'bot', href: hrefQuery(['account'], { tab: 'agents' }) },
    { id: 'tokens', label: 'Indexing tokens', icon: 'key-round', href: hrefQuery(['account'], { tab: 'tokens' }) },
    { id: 'requests', label: 'My requests', icon: 'history', href: hrefQuery(['account'], { tab: 'requests' }) },
  ] as const;

  const tab = $derived.by(() => {
    const t = new URLSearchParams(query).get('tab');
    return tabs.some((x) => x.id === t) ? (t as string) : 'agents';
  });
</script>

<PageHead title="Account">
  {#snippet lead()}Your agents, the tokens of your indexing scripts and what you and your agents asked.{/snippet}
</PageHead>
<Tabs label="Account sections" selected={tab} items={[...tabs]} />
<div class="page-body stack">
  {#if tab === 'tokens'}
    <Tokens />
  {:else if tab === 'requests'}
    <Requests />
  {:else}
    <AgentsList client={api} />
  {/if}
</div>
