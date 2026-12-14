<script lang="ts">
  // Check code (FR-037, FR-030): pasted code checked against the libraries of the active view, as agents do before
  // they finish. Shows the verdict, the scope checked against, and problems and warnings with line and suggestions.
  // A language that cannot be checked says so, and nothing is claimed as verified. Changing the view checks again.
  import { Button, Field, PageHead, Status, Tag } from '@webmcp-kit/ui';
  import ExploreHead from '../../atlas/ExploreHead.svelte';
  import Findings from '../../atlas/Findings.svelte';
  import { problemText, projectBody, type Finding, type ToolError } from '../../atlas/explore';
  import type { PageProps } from '../../lib/page';
  import { api } from '../../lib/session';

  interface Answer extends ToolError {
    scope: string | string[];
    checked: boolean;
    language?: string;
    note?: string;
    verdict: string;
    checked_references: number;
    references: string[];
    indexed_imports: string[];
    problems: Finding[];
    warnings: Finding[];
  }

  let props: PageProps = $props();
  $effect(() => void props);

  let code = $state('');
  let answer = $state<Answer | null>(null);
  let error = $state('');
  let busy = $state(false);
  let checkedOnce = false;

  const scopeText = $derived(answer ? (Array.isArray(answer.scope) ? answer.scope.join(', ') : answer.scope) : '');

  async function run() {
    busy = true;
    error = '';
    try {
      const a = await api.post<Answer>('/check', { code, ...projectBody() });
      if (a.error) {
        error = a.error;
        answer = null;
      } else answer = a;
      checkedOnce = true;
    } catch (e) {
      error = problemText(e);
      answer = null;
    } finally {
      busy = false;
    }
  }

  function submit(e: SubmitEvent) {
    e.preventDefault();
    void run();
  }
</script>

<ExploreHead current="check" onview={() => (checkedOnce ? void run() : undefined)} />
<PageHead title="Check code">
  {#snippet lead()}Paste code to see whether every name it uses exists in the libraries of the view.{/snippet}
</PageHead>

<div class="page-body stack-lg">
  <form class="stack" onsubmit={submit}>
    <Field label="Code" help="One file at a time; it is checked, not stored.">
      {#snippet children(f)}
        <textarea
          class="input mono"
          rows="14"
          spellcheck="false"
          id={f.id}
          aria-describedby={f.describedby}
          bind:value={code}></textarea>
      {/snippet}
    </Field>
    <div class="form-actions">
      <Button icon="check" type="submit" variant="primary" disabled={busy}>Check</Button>
    </div>
    {#if error}<Status>{error}</Status>{/if}
  </form>

  {#if answer}
    <section class="stack" aria-labelledby="verdict-h">
      <h2 id="verdict-h">Verdict</h2>
      {#if !answer.checked}
        <Status kind="warning">{answer.note ?? 'This code was not checked.'}</Status>
      {:else if answer.problems.length === 0 && answer.warnings.length === 0}
        <Status kind="success">No problems found in {answer.checked_references} checked reference(s).</Status>
      {:else}
        <Status kind={answer.problems.length ? 'error' : 'warning'}>{answer.verdict}</Status>
      {/if}
      <dl class="row">
        <dt class="muted">Checked against</dt>
        <dd>
          {#if scopeText}<Tag icon="library">{scopeText}</Tag>{:else}<span class="muted">no library</span>{/if}
        </dd>
        {#if answer.language}<dt class="muted">Language</dt>
          <dd>{answer.language}</dd>{/if}
        {#if answer.checked}<dt class="muted">References checked</dt>
          <dd class="num">{answer.checked_references}</dd>{/if}
      </dl>
      {#if answer.problems.length}<Findings title="Problems" kind="error" items={answer.problems} />{/if}
      {#if answer.warnings.length}<Findings title="Warnings" kind="warning" items={answer.warnings} />{/if}
      {#if answer.indexed_imports.length}
        <p class="muted">
          Imports found in the view: {#each answer.indexed_imports as i, n (i)}{n ? ', ' : ''}<code>{i}</code>{/each}
        </p>
      {/if}
    </section>
  {/if}
</div>
