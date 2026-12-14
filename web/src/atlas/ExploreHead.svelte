<script lang="ts">
  // The top of every explore screen: the explore tabs and the active view.
  import { Tabs } from '@webmcp-kit/ui';
  import { explorePages } from '../lib/routes';
  import ScopeSelect from './ScopeSelect.svelte';

  let { current, onview }: { current: string; onview?: () => void } = $props();
</script>

<div class="spread">
  <Tabs label="Explore" selected={current === 'entry' ? 'browse' : current} items={explorePages} />
  <ScopeSelect onchange={onview} />
</div>
