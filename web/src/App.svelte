<script lang="ts">
  import {
    AppShell,
    Button,
    Empty,
    Icon,
    PageHead,
    Skeleton,
    SignInCard,
    Tabs,
    errorText,
    toast,
  } from '@webmcp-kit/ui';
  import { href, matchRoute } from '@webmcp-kit/ui/lib/router';
  import type { Component } from 'svelte';
  import { lead, logo, productName } from './brand';
  import type { PageProps } from './lib/page';
  import { adminPages, nav, navOf, routes } from './lib/routes';
  import { session, signOut, start } from './lib/session';
  import Account from './routes/account/Account.svelte';
  import Authorize from './routes/account/Authorize.svelte';
  import Device from './routes/account/Device.svelte';
  import Audit from './routes/admin/Audit.svelte';
  import Backup from './routes/admin/Backup.svelte';
  import Hosts from './routes/admin/Hosts.svelte';
  import Members from './routes/admin/Members.svelte';
  import Usage from './routes/admin/Usage.svelte';
  import Browse from './routes/explore/Browse.svelte';
  import Check from './routes/explore/Check.svelte';
  import Entry from './routes/explore/Entry.svelte';
  import Search from './routes/explore/Search.svelte';
  import Versions from './routes/explore/Versions.svelte';
  import Libraries from './routes/libraries/Libraries.svelte';
  import Library from './routes/libraries/Library.svelte';
  import Project from './routes/projects/Project.svelte';
  import Projects from './routes/projects/Projects.svelte';

  const pages: Record<string, Component<PageProps>> = {
    libraries: Libraries,
    library: Library,
    projects: Projects,
    project: Project,
    search: Search,
    browse: Browse,
    entry: Entry,
    check: Check,
    versions: Versions,
    account: Account,
    device: Device,
    authorize: Authorize,
    members: Members,
    hosts: Hosts,
    audit: Audit,
    usage: Usage,
    backup: Backup,
  };

  let hash = $state(window.location.hash);
  $effect(() => {
    const onHash = () => (hash = window.location.hash);
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  });

  const route = $derived(matchRoute(routes, hash));
  const query = $derived(hash.includes('?') ? hash.slice(hash.indexOf('?') + 1) : '');
  // A new key re-creates the page: another library, another tab or another search is a fresh screen.
  const routeKey = $derived(hash.split('?')[0] ?? '');
  const adminIds = new Set(adminPages.map((p) => p.id));
  const onAdminPage = $derived(adminIds.has(route.name));
  const account = $derived(session.account);
  const returnTo = $derived(`/${hash}`);
  const Page = $derived(pages[route.name]);

  // AppShell titles signed-in pages from their h1; the sign-in card is outside the shell, and a page still
  // loading the session keeps the product name.
  $effect(() => {
    if (!session.loaded) document.title = productName;
    else if (!account) document.title = `Sign in · ${productName}`;
  });

  async function signOutOrSay(): Promise<void> {
    try {
      await signOut();
    } catch (err) {
      toast(`We could not sign you out: ${errorText(err)} You are still signed in; try again.`, 'error');
    }
  }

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
    current={navOf[route.name] ?? route.name}
    account={{ name: account.name, email: account.email, admin: account.admin }}
    adminMenu={adminPages.map(({ label, icon, href }) => ({ label, icon, href }))}
    {routeKey}
    onsignout={() => void signOutOrSay()}
  >
    {#snippet accountMenu(close)}
      <a
        class="menu-item"
        href={href('account')}
        aria-current={route.name === 'account' ? 'page' : undefined}
        onclick={close}
      >
        <Icon name="circle-user" size={18} />Account
      </a>
      <a class="menu-item" href="{href('account')}?tab=tokens" onclick={close}>
        <Icon name="key-round" size={18} />Indexing tokens
      </a>
      <a class="menu-item" href="{href('account')}?tab=requests" onclick={close}>
        <Icon name="history" size={18} />My requests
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
    {:else if Page}
      {#key `${routeKey}?${query}`}
        <Page params={route.params} {query} />
      {/key}
    {:else}
      <PageHead title="Page not found" />
      <Empty>
        There is nothing at this address.
        {#snippet action()}<Button icon="library" href={href()}>Back to libraries</Button>{/snippet}
      </Empty>
    {/if}
  </AppShell>
{/if}
