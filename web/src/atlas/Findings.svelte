<script lang="ts">
  // The problems or warnings of a code check: line, message and what to use instead (similar names, the overloads
  // that exist, releases where the name exists).
  import { Icon, Tag } from '@webmcp-kit/ui';
  import type { Finding } from './explore';

  interface Props {
    title: string;
    items: Finding[];
    kind: 'error' | 'warning';
  }
  let { title, items, kind }: Props = $props();
  const id = $props.id();
</script>

<section class="stack-sm" aria-labelledby={id}>
  <h2 {id}>{title} ({items.length})</h2>
  <ul class="list">
    {#each items as f, i (i)}
      {@const similar = [...(f.did_you_mean ?? []), ...(f.suggest ?? [])]}
      <li class="stack-sm">
        <div class="row">
          {#if f.line !== undefined}<Tag>Line {f.line}</Tag>{/if}
          <span class="em-status {kind === 'error' ? 'danger' : 'warning'}">
            <Icon name={kind === 'error' ? 'circle-alert' : 'triangle-alert'} /><span class="sr-only">
              {kind === 'error' ? 'Problem' : 'Warning'}:
            </span>
          </span>
          <span>{f.problem}</span>
        </div>
        {#if similar.length}
          <div class="row">
            <span class="muted">Did you mean</span>{#each similar as s (s)}<code>{s}</code>{/each}
          </div>
        {/if}
        {#if f.overloads?.length}
          <div class="stack-sm">
            <span class="muted">Overloads that exist</span>
            {#each f.overloads as o (o)}<code>{o}</code>{/each}
          </div>
        {/if}
        {#if f.exists_in_other_versions?.length}
          <div class="stack-sm">
            <span class="muted">Exists in other releases</span>
            {#each f.exists_in_other_versions as o (o)}<code>{o}</code>{/each}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
</section>
