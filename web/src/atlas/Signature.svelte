<script lang="ts">
  // A declaration as code: a link to its entry when `fqn` is given, and a deprecation badge (with the reason as its
  // title) when the entry is deprecated.
  import { Badge } from '@webmcp-kit/ui';
  import { entryHref } from './explore';

  interface Props {
    signature: string;
    /** Links the signature to this entry. */
    fqn?: string;
    /** true, or the reason it is deprecated. */
    deprecated?: boolean | string;
  }
  let { signature, fqn, deprecated = false }: Props = $props();
</script>

<span class="row">
  {#if fqn}<a href={entryHref(fqn)}><code>{signature}</code></a>{:else}<code>{signature}</code>{/if}
  {#if deprecated}
    <Badge tone="warning" icon="triangle-alert" title={typeof deprecated === 'string' ? deprecated : undefined}>
      deprecated
    </Badge>
  {/if}
</span>
