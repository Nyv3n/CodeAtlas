// Indexing jobs started from the Library detail screen. The last job per library is kept for the browser tab, so its
// status line survives switching tabs and coming back to the library (not a reload). JobLine polls it.
import { api } from '../../lib/session';
import { problemText } from './library';

export interface Job {
  id: number;
  kind: string;
  library_id: number | null;
  version: string;
  status: 'queued' | 'running' | 'done' | 'failed';
  progress: string;
  counts: Record<string, unknown>;
  error: string | null;
}

export interface Tracked {
  id: number;
  version: string;
  job: Job | null;
  /** Set when the job is done or failed, or its status could not be read. */
  finished: boolean;
  /** Why the status could not be read. */
  unreadable: string;
}

const tracked = $state<Record<number, Tracked>>({});

/** trackJob remembers a job just started for a library; its line replaces the previous one. */
export function trackJob(library: number, id: number, version: string): void {
  tracked[library] = { id, version, job: null, finished: false, unreadable: '' };
}

export function trackedJob(library: number): Tracked | undefined {
  return tracked[library];
}

/** forgetJobs drops every remembered job (tests). */
export function forgetJobs(): void {
  for (const k of Object.keys(tracked)) delete tracked[Number(k)];
}

/** pollJob reads the job once; true when it has just finished. */
export async function pollJob(library: number, id: number): Promise<boolean> {
  let job: Job | null = null;
  let unreadable = '';
  try {
    job = await api.get<Job>(`/jobs/${id}`);
  } catch (e) {
    unreadable = problemText(e);
  }
  const t = tracked[library];
  if (!t || t.id !== id) return false;
  if (job) t.job = job;
  t.unreadable = unreadable;
  t.finished = unreadable !== '' || job?.status === 'done' || job?.status === 'failed';
  return t.finished;
}

const countWords: [string, string, boolean][] = [
  ['files', 'files', true],
  ['symbols', 'symbols', true],
  ['new_entries', 'new entries', true],
  ['reused_from_other_versions', 'reused from other versions', false],
  ['removed_entries', 'removed entries', false],
  ['skipped_total', 'files skipped', false],
];

/** countsText lists a finished job's counts ("12 files, 30 symbols, 40 new entries"). */
export function countsText(counts: Record<string, unknown>): string {
  const parts: string[] = [];
  for (const [key, word, always] of countWords) {
    const n = counts[key];
    if (typeof n === 'number' && (always || n > 0)) parts.push(`${n} ${word}`);
  }
  return parts.join(', ');
}

/** jobText is the one status line of a job. */
export function jobText(t: Tracked): string {
  const head = `Release ${t.job?.version || t.version}`;
  if (t.unreadable) return `${head}: the job's status cannot be read: ${t.unreadable}`;
  const j = t.job;
  if (!j) return `${head}: submitted.`;
  switch (j.status) {
    case 'queued':
      return `${head}: queued, waiting for its turn.`;
    case 'running':
      return `${head}: running (${j.progress})…`;
    case 'done': {
      const c = countsText(j.counts);
      return `${head}: done${c ? `: ${c}` : ''}.`;
    }
    default:
      return `${head}: failed: ${j.error ?? 'no reason given'}. Nothing changed.`;
  }
}

/** jobKind is the Status kind of a job line. */
export function jobKind(t: Tracked): 'info' | 'success' | 'error' {
  if (t.unreadable || t.job?.status === 'failed') return 'error';
  return t.job?.status === 'done' ? 'success' : 'info';
}
