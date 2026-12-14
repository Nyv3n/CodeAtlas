<script lang="ts">
  // Script sign-in approval: the kit's device flow with CodeAtlas's own form. Approval gives the script an
  // indexing token for one library the member maintains (or every library they may index), never retrieval.
  import { Button, DeviceApprove, Field, PageHead, Status, toast } from '@webmcp-kit/ui';
  import { hrefQuery } from '@webmcp-kit/ui/lib/router';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';

  let { query }: PageProps = $props();
  // svelte-ignore state_referenced_locally
  const code = new URLSearchParams(query).get('code') ?? '';

  let maintained = $state<string[]>([]);
  let result = $state<'approved' | 'denied' | null>(null);

  async function loadLibraries() {
    try {
      const page = await api.get<{ items: { name: string; can_maintain: boolean }[] }>('/libraries');
      maintained = page.items.filter((l) => l.can_maintain).map((l) => l.name);
    } catch {
      maintained = [];
    }
  }
  void loadLibraries();

  function ondone(r: 'approved' | 'denied') {
    result = r;
    toast(r === 'approved' ? 'The script was approved.' : 'The script was denied.');
  }

  const tokens = hrefQuery(['account'], { tab: 'tokens' });
</script>

{#if result}
  <PageHead title="Sign in a script" />
  <div class="page-body stack narrow">
    {#if result === 'approved'}
      <Status kind="success">
        Approved. The script receives its token the next time it asks; you can close this page.
      </Status>
    {:else}
      <Status kind="info">Denied. The script gets no token.</Status>
    {/if}
    <div class="row"><Button icon="key-round" href={tokens}>Indexing tokens</Button></div>
  </div>
{:else}
  <DeviceApprove client={api} {code} {ondone}>
    {#snippet fields({ values, errors })}
      <p>
        Approving gives this script an <strong>indexing token</strong>: it may upload and delete releases of the chosen
        library, or of every library you maintain, with your rights, for 30 days. It cannot search or read code.
      </p>
      <Field
        label="Library"
        help="Leave “As the script asks” to keep the library shown above; without one, the token may index every library you maintain."
        error={errors.library}
      >
        {#snippet children(f)}
          <select
            class="input"
            id={f.id}
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            value={values.library}
            onchange={(e) => (values.library = e.currentTarget.value)}
          >
            <option value="">As the script asks</option>
            {#each maintained as name (name)}<option value={name}>{name}</option>{/each}
          </select>
        {/snippet}
      </Field>
      <Field label="Token label" help="Shown in your indexing tokens; default “script sign-in”." error={errors.label}>
        {#snippet children(f)}
          <input
            class="input"
            id={f.id}
            maxlength="100"
            autocomplete="off"
            aria-describedby={f.describedby}
            aria-invalid={f.invalid}
            value={values.label}
            oninput={(e) => (values.label = e.currentTarget.value)}
          />
        {/snippet}
      </Field>
    {/snippet}
  </DeviceApprove>
{/if}
