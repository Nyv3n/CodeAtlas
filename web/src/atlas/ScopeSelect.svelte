<script lang="ts">
  // The view selector (FR-038): "Everything I can read" or one of the member's projects. A remembered project that is
  // gone or no longer shared falls back to everything. Changing it reloads the explore screen through `onchange`.
  import { errorText } from '@webmcp-kit/ui';
  import { api } from '../lib/session';
  import { setView, view } from '../lib/view.svelte';

  interface Project {
    id: number;
    name: string;
  }
  let { onchange }: { onchange?: () => void } = $props();
  const id = $props.id();
  let projects = $state<Project[]>([]);
  let error = $state('');

  $effect(() => {
    api
      .get<{ items: Project[] }>('/projects')
      .then((r) => {
        projects = r.items;
        if (view.project !== null && !projects.some((p) => p.id === view.project)) setView(null);
      })
      .catch((e: unknown) => (error = errorText(e)));
  });

  function choose(e: Event) {
    const v = (e.currentTarget as HTMLSelectElement).value;
    setView(v === '' ? null : Number(v));
    onchange?.();
  }
</script>

<div class="field scope-select">
  <label class="field-label" for={id}>View</label>
  <select
    class="input"
    {id}
    value={view.project === null ? '' : String(view.project)}
    onchange={choose}
    aria-describedby={error ? `${id}-error` : undefined}
  >
    <option value="">Everything I can read</option>
    {#each projects as p (p.id)}
      <option value={String(p.id)}>Project {p.name}</option>
    {/each}
  </select>
  {#if error}<span class="field-error" id="{id}-error" role="alert">{error}</span>{/if}
</div>
