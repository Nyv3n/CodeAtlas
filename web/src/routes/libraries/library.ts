// Shapes and wording shared by the Libraries and Library detail screens (answers of /api/v1/libraries...).
import { ApiError, errorText } from '@webmcp-kit/ui';

export interface Person {
  id: number;
  name: string;
  email: string;
}

export interface Release {
  version: string;
  status: string;
  entries: number;
  language_version: string | null;
  language_version_source: string | null;
  channel: string;
  source_ref: string | null;
  indexed_at: number | null;
}

export interface SourceLink {
  url: string;
  state: string;
  last_fetch_at: number | null;
  last_fetch_status: string | null;
}

export interface LibraryView {
  id: number;
  name: string;
  language: string;
  visibility: string;
  owner: Person;
  /** owner, maintain, read, global, or null for an administrator who manages it without reading it. */
  access: string | null;
  can_maintain: boolean;
  can_manage: boolean;
  created_at: number;
  source_link: SourceLink | null;
  releases: Release[];
}

export interface Grant extends Person {
  level: string;
  granted_at: number;
}

export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

export const languages: { value: string; label: string }[] = [
  { value: 'java', label: 'Java' },
  { value: 'csharp', label: 'C#' },
];

/** languageLabel names a stored language ("csharp" → "C#"). */
export function languageLabel(language: string): string {
  return languages.find((l) => l.value === language)?.label ?? language;
}

/** levelLabel names a grant level. */
export function levelLabel(level: string): string {
  return level === 'maintain' ? 'read and index' : level;
}

/** accessLabel names the signed-in member's access to a library. */
export function accessLabel(access: string | null): string {
  return access === null ? 'administrator' : levelLabel(access);
}

/** languageVersionText tells a release's language version and how it was determined. */
export function languageVersionText(r: Release): string {
  if (!r.language_version) return 'unknown';
  const src = r.language_version_source;
  if (!src) return r.language_version;
  return `${r.language_version} · ${src === 'declared' ? 'declared' : `detected from ${src}`}`;
}

/** channelText tells how a release came in ("git v1.2.0", "upload"). */
export function channelText(r: Release): string {
  return r.source_ref ? `${r.channel} ${r.source_ref}` : r.channel;
}

/** iso turns unix milliseconds into the ISO string <Time> wants. */
export function iso(ms: number): string {
  return new Date(ms).toISOString();
}

/** plural: "1 release", "2 releases". */
export function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`;
}

/** problemText is the server's message with its suggestion. */
export function problemText(e: unknown): string {
  const s = e instanceof ApiError ? e.problem?.suggestion : undefined;
  return s ? `${errorText(e)} (${s})` : errorText(e);
}

/**
 * formError splits a failed form request: a message for one of the form's fields (by the problem's `field`), or for
 * the form as a whole.
 */
export function formError(e: unknown, fields: string[]): { field: string; text: string } {
  const f = e instanceof ApiError ? e.problem?.field : undefined;
  return { field: f && fields.includes(f) ? f : '', text: problemText(e) };
}
