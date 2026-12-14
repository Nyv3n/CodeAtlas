<script lang="ts">
  // Administration: how backups are made. Backup and restore are server commands; nothing is run from here.
  import { CopyButton, PageHead, Status } from '@webmcp-kit/ui';
  import type { PageProps } from '../../lib/page';

  let props: PageProps = $props();
  $effect(() => void props);
</script>

<PageHead title="Backup">
  {#snippet lead()}Backups are made and restored on the server, not in the browser.{/snippet}
</PageHead>
<div class="page-body stack">
  <section class="stack-sm" aria-labelledby="backup-heading">
    <h2 id="backup-heading">Make a backup</h2>
    <p>Stop the service, then run against its data directory:</p>
    <div class="copy-block">
      <pre><code>codeatlas backup &lt;file&gt;</code></pre>
      <CopyButton text="codeatlas backup <file>" label="Copy" title="Copy the backup command" />
    </div>
    <p class="muted">
      The file holds everything: libraries, notes, members, credentials and the audit log. Keep it as safe as the
      server.
    </p>
  </section>
  <section class="stack-sm" aria-labelledby="restore-heading">
    <h2 id="restore-heading">Restore a backup</h2>
    <p>Stop the service, then run against its data directory:</p>
    <div class="copy-block">
      <pre><code>codeatlas restore &lt;file&gt;</code></pre>
      <CopyButton text="codeatlas restore <file>" label="Copy" title="Copy the restore command" />
    </div>
    <p class="muted">Restoring replaces the data directory's contents with the backup.</p>
  </section>
  <Status kind="info">
    A backup cannot be downloaded through the browser on purpose, and an index from the earlier Python version cannot be
    imported: index its libraries again.
  </Status>
</div>
