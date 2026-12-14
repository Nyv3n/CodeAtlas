<script lang="ts">
  // The status line of the last indexing job started for this library: polls GET /jobs/{id} about every second until
  // it is done or failed, and stops when the screen goes away.
  import { Status } from '@webmcp-kit/ui';
  import { untrack } from 'svelte';
  import { jobKind, jobText, pollJob, trackedJob } from './jobs.svelte';

  let { library, onfinish }: { library: number; onfinish: () => void } = $props();

  const t = $derived(trackedJob(library));

  $effect(() => {
    const id = t?.id;
    if (id === undefined || untrack(() => t?.finished)) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => {
      const finished = await pollJob(library, id);
      if (stopped) return;
      if (finished) untrack(onfinish);
      else if (!trackedJob(library)?.finished) timer = setTimeout(() => void tick(), 1000);
    };
    void tick();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });
</script>

{#if t}
  <Status kind={jobKind(t)}>{jobText(t)}</Status>
{/if}
