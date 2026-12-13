<script lang="ts">
  import { AppShell, Button, Empty, Icon, PageHead, Skeleton, SignInCard, Tabs } from '@webmcp-kit/ui';
  import { href, matchRoute } from '@webmcp-kit/ui/lib/router';
  import { lead, logo, productName } from './brand';
  import { adminPages, nav, pageLabels, routes } from './lib/routes';
  import { session, signOut, start } from './lib/session';

  let hash = $state(window.location.hash);
  $effect(() => {
    const onHash = () => (hash = window.location.hash);
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  });

  const route = $derived(matchRoute(routes, hash));
  const routeKey = $derived(`${route.name}:${JSON.stringify(route.params)}`);
  const adminIds = new Set(adminPages.map((p) => p.id));
  const onAdminPage = $derived(adminIds.has(route.name));
  const account = $derived(session.account);
  const returnTo = $derived(`/${hash}`);

  void start();
</script>

{#if !session.loaded}
  <main class="app-main"><Skeleton kind="cards" count={3} /></main>
{:else if !account}
  {#snippet why()}{session.error}{/snippet}
  <SignInCard product={{ name: productName, logo }} {lead} {returnTo} reason={session.error ? why : undefined} />
{:else}
  <AppShell
    product={{ name: productName, logo, home: href() }}
    {nav}
    current={route.name}
    account={{ name: account.name, email: account.email, admin: account.admin }}
    adminMenu={adminPages.map(({ label, icon, href }) => ({ label, icon, href }))}
    {routeKey}
    onsignout={() => void signOut()}
  >
    {#snippet accountMenu(close)}
      <a class="menu-item" href={href('account')} aria-current={route.name === 'account' ? 'page' : undefined} onclick={close}>
        <Icon name="circle-user" size={18} />Account
      </a>
    {/snippet}
    {#if account.admin && onAdminPage}
      <Tabs label="Admin pages" selected={route.name} items={adminPages} />
    {/if}
    {#if onAdminPage && !account.admin}
      <PageHead title="Admins only" />
      <Empty>
        This page is for administrators of {productName}.
        {#snippet action()}<Button icon="library" href={href()}>Back to libraries</Button>{/snippet}
      </Empty>
    {:else if route.name in pageLabels}
      <PageHead title={pageLabels[route.name] ?? ''} />
    {:else}
      <PageHead title="Page not found" />
      <Empty>
        There is nothing at this address.
        {#snippet action()}<Button icon="library" href={href()}>Back to libraries</Button>{/snippet}
      </Empty>
    {/if}
  </AppShell>
{/if}
