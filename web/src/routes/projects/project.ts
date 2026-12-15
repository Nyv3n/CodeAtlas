// Shapes of the project answers (internal/service/projects.go, credentials.go) and small helpers shared by the
// project screens.
import { ApiError, errorText } from '@webmcp-kit/ui';

export interface Person {
  id: number;
  name: string;
  email: string;
}

export interface ProjectLibrary {
  alias: string;
  pinned_version: string | null;
  /** False when the viewing member may not read the library; then only the alias is known. */
  available: boolean;
  library_id?: number;
  name?: string;
  language?: string;
  /** A library of another language, added before projects took only their own language; the owner removes it. */
  language_mismatch?: boolean;
}

export interface Project {
  id: number;
  name: string;
  slug: string;
  language: string;
  language_version: string | null;
  owner: Person;
  /** True for the project's owner. */
  mine: boolean;
  libraries: ProjectLibrary[];
  has_workspace: boolean;
  created_at: number;
  /** Only for the owner. */
  members?: Person[];
  /** Detail only: the rules for an agent's memory file. */
  memory_block?: { version: number; marker: string; text: string };
}

export interface Credential {
  id: number;
  label: string;
  hint: string;
  created_at: number;
  expires_at: number;
  last_used_at: number | null;
  revoked_at: number | null;
  active?: boolean;
}

export interface Release {
  version: string;
  status: string;
  language_version: string | null;
}

export interface LibrarySummary {
  id: number;
  name: string;
  language: string;
}

export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

export { languageLabel } from '../../atlas/languages.svelte';

/** iso turns the server's unix milliseconds into the ISO string the Time component wants. */
export function iso(ms: number): string {
  return new Date(ms).toISOString();
}

/** problemText is the server's message with its suggestion. */
export function problemText(e: unknown): string {
  const s = e instanceof ApiError ? e.problem?.suggestion : undefined;
  return s ? `${errorText(e)} (${s})` : errorText(e);
}

/** problemField names the form field a rejected request is about, if the server said so. */
export function problemField(e: unknown): string {
  return e instanceof ApiError ? (e.problem?.field ?? '') : '';
}

export function notFound(e: unknown): boolean {
  return e instanceof ApiError && (e.status === 404 || e.status === 403);
}

/** all reads every page of a list answer (at most `max` pages). */
export async function all<T>(get: (path: string) => Promise<Page<T>>, path: string, max = 20): Promise<T[]> {
  const out: T[] = [];
  let cursor: string | null = null;
  for (let i = 0; i < max; i++) {
    const sep = path.includes('?') ? '&' : '?';
    const page: Page<T> = await get(cursor ? `${path}${sep}cursor=${encodeURIComponent(cursor)}` : path);
    out.push(...page.items);
    cursor = page.next_cursor;
    if (!cursor) break;
  }
  return out;
}
