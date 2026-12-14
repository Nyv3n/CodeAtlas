<script lang="ts">
  // The side panel of Browse and Entry: a library selector, a filter and the packages of the view as groups that open
  // and close (buttons with aria-expanded), each listing its top-level types as links to Entry. Choosing a library
  // goes to Browse for it. Below 1024 px the panel starts closed behind its "Packages" summary.
  import { Badge, Field, Icon } from '@webmcp-kit/ui';
  import { browseHref, entryHref, packageOf, type ScopeLibrary, type TreePackage } from './explore';

  interface Props {
    libraries: ScopeLibrary[];
    /** The chosen library's name, "" for all. */
    library: string;
    packages: TreePackage[];
    /** The type to mark as the current page. */
    current?: string;
    /** The package to open at first. */
    openPackage?: string;
  }
  let { libraries, library, packages, current = '', openPackage = '' }: Props = $props();

  const wide = typeof window.matchMedia !== 'function' || !window.matchMedia('(max-width: 1023.98px)').matches;
  let filter = $state('');
  let opened = $state<Record<string, boolean>>({});

  const keyOf = (p: TreePackage) => `${p.library} ${p.package}`;
  const several = $derived(new Set(packages.map((p) => p.library)).size > 1);
  const start = $derived(openPackage || (current ? packageOf(current) : ''));

  const shown = $derived.by(() => {
    const f = filter.trim().toLowerCase();
    if (!f) return packages;
    const out: TreePackage[] = [];
    for (const p of packages) {
      if (p.package.toLowerCase().includes(f)) out.push(p);
      else {
        const types = p.types.filter((t) => t.name.toLowerCase().includes(f));
        if (types.length > 0) out.push({ ...p, types });
      }
    }
    return out;
  });

  function isOpen(p: TreePackage): boolean {
    if (filter.trim()) return true;
    return opened[keyOf(p)] ?? p.package === start;
  }

  function toggle(p: TreePackage) {
    opened[keyOf(p)] = !isOpen(p);
  }

  function chooseLibrary(e: Event) {
    window.location.hash = browseHref((e.currentTarget as HTMLSelectElement).value);
  }
</script>

<details class="collapse" open={wide}>
  <summary><Icon name="folder-tree" />Packages<Icon name="chevron-down" /></summary>
  <div class="collapse-body stack">
    <Field label="Library">
      {#snippet children(f)}
        <select class="input" id={f.id} aria-describedby={f.describedby} value={library} onchange={chooseLibrary}>
          <option value="">All libraries</option>
          {#each libraries as l (l.name)}
            <option value={l.name}>
              {l.name}{l.versions.length ? ` (${l.versions.map((v) => v.version).join(', ')})` : ''}
            </option>
          {/each}
        </select>
      {/snippet}
    </Field>
    <Field label="Filter" help="Type or package name">
      {#snippet children(f)}
        <input class="input" type="search" id={f.id} aria-describedby={f.describedby} bind:value={filter} />
      {/snippet}
    </Field>
    <nav aria-label="Packages">
      {#if shown.length === 0}
        <p class="muted">{filter.trim() ? 'No package or type matches.' : 'Nothing indexed.'}</p>
      {:else}
        <ul class="stack-sm">
          {#each shown as p (keyOf(p))}
            {@const open = isOpen(p)}
            <li>
              <button type="button" class="btn btn-link btn-sm" aria-expanded={open} onclick={() => toggle(p)}>
                <Icon name="chevron-down" />
                <span class="mono">{p.package}</span>
                <span class="muted">({p.types.length}{several ? `, ${p.library}` : ''})</span>
              </button>
              {#if open}
                <ul class="stack-sm">
                  {#each p.types as t (t.fqn)}
                    <li>
                      <a class="mono" href={entryHref(t.fqn)} aria-current={t.fqn === current ? 'page' : undefined}>
                        {t.name}
                      </a>
                      {#if t.deprecated}<Badge tone="warning">deprecated</Badge>{/if}
                    </li>
                  {/each}
                </ul>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    </nav>
  </div>
</details>
