<script lang="ts">
  // Marks text that is a hint, not a fact about the code: notes by members and descriptions written by agents
  // (constitution: facts and hints stay separate). The word carries the meaning; the title says where it comes from.
  import { Badge } from '@webmcp-kit/ui';

  let { source }: { source: 'agent' | 'note' } = $props();
</script>

{#if source === 'agent'}
  <Badge tone="info" icon="bot" title="Written by an agent. The source code is the truth.">
    Hint, written by an agent
  </Badge>
{:else}
  <Badge tone="info" icon="pencil" title="Written by a member. The source code is the truth.">
    Hint, written by a member
  </Badge>
{/if}
