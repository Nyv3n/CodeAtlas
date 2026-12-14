<script lang="ts">
  // Administration: the audit log, newest first, with the kit's filters and cursor pager.
  import { AuditTable, PageHead } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';

  let props: PageProps = $props();
  $effect(() => void props);
</script>

<PageHead title="Audit log">
  {#snippet lead()}Who did what, when, and with what outcome. It never holds secrets.{/snippet}
</PageHead>
<div class="page-body">
  <AuditTable client={api} />
</div>
