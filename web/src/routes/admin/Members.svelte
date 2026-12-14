<script lang="ts">
  // Administration: who may sign in and administer (the kit's allow-list), and who owns which library.
  import { AllowListAdmin, PageHead, Tabs } from '@webmcp-kit/ui';
  import { hrefQuery } from '@webmcp-kit/ui/lib/router';
  import type { PageProps } from '../../lib/page';
  import { api, session } from '../../lib/session';
  import LibrariesAdmin from './LibrariesAdmin.svelte';

  let { query }: PageProps = $props();

  const tabs = [
    { id: 'people', label: 'People', icon: 'users', href: hrefQuery(['admin', 'members'], { tab: 'people' }) },
    {
      id: 'libraries',
      label: 'Libraries',
      icon: 'library',
      href: hrefQuery(['admin', 'members'], { tab: 'libraries' }),
    },
  ] as const;
  const tab = $derived(new URLSearchParams(query).get('tab') === 'libraries' ? 'libraries' : 'people');
  const me = $derived({ email: session.account?.email ?? '' });
</script>

<PageHead title="Members">
  {#snippet lead()}Who may sign in, who administers, and who owns each library.{/snippet}
</PageHead>
<Tabs label="Members sections" selected={tab} items={[...tabs]} />
<div class="page-body stack">
  {#if tab === 'libraries'}
    <LibrariesAdmin />
  {:else}
    <AllowListAdmin client={api} {me} />
  {/if}
</div>
