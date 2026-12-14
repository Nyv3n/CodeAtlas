<script lang="ts">
  // Agent connection approval: the kit's consent page. The project is the one in the agent's MCP address
  // (`/p/<project>/mcp`), named by the request's resource; approving sends the browser back to the agent.
  import { ConsentPage } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';

  let { query }: PageProps = $props();
</script>

<ConsentPage client={api} {query} ondone={(to) => window.location.assign(to)} />
