// Shapes of the retrieval answers (internal/transport/rest/retrieval.go) and small helpers the explore screens share.
import { ApiError, errorText, hrefQuery } from '@webmcp-kit/ui';
import { view } from '../lib/view.svelte';

export interface ScopeRelease {
  version: string;
  symbols: number;
  language_version: string | null;
  language_version_source: string | null;
}
export interface ScopeLibrary {
  name: string;
  language: string;
  latest: string | null;
  versions: ScopeRelease[];
}
export interface ScopeView {
  project: number | null;
  language: string;
  language_version: string;
  libraries: ScopeLibrary[];
}

export interface TreeType {
  name: string;
  kind: string;
  fqn: string;
  members: number;
  deprecated: boolean;
}
export interface TreePackage {
  library: string;
  package: string;
  types: TreeType[];
}

/** A tool answer may be {"error": ...} with status 200: a refused request, not a failure. */
export interface ToolError {
  error?: string;
  hint?: string;
}

/** projectBody is the active view for a POST body: `project` as a number, or nothing for everything. */
export function projectBody(): { project?: number } {
  return view.project === null ? {} : { project: view.project };
}

/** problemText is the server's message with its suggestion. */
export function problemText(e: unknown): string {
  const s = e instanceof ApiError ? e.problem?.suggestion : undefined;
  return s ? `${errorText(e)} (${s})` : errorText(e);
}

/** aliasOf is the library name of "alias@version". */
export function aliasOf(library: string): string {
  return library.split('@')[0] ?? library;
}

export function entryHref(fqn: string): string {
  return hrefQuery(['explore', 'entry'], { fqn });
}

export function browseHref(library = '', pkg = ''): string {
  return hrefQuery(['explore', 'browse'], { library, package: pkg });
}

export function historyHref(fqn: string): string {
  return hrefQuery(['explore', 'versions'], { tab: 'history', fqn });
}

/** typeOf is the type a member belongs to ("a.B#c" gives "a.B"); a type is its own. */
export function typeOf(fqn: string): string {
  return fqn.split('#')[0] ?? fqn;
}

/** packageOf is the package of a type name, guessed from the last dot. */
export function packageOf(fqn: string): string {
  const t = typeOf(fqn);
  const i = t.lastIndexOf('.');
  return i < 0 ? '' : t.slice(0, i);
}

/** isoOf turns unix milliseconds into the ISO string <Time> wants. */
export function isoOf(ms: number): string {
  return new Date(ms).toISOString();
}

/** stripDeprecated splits the "[DEPRECATED] " marker of outline lines from the signature. */
export function stripDeprecated(line: string): { signature: string; deprecated: boolean } {
  const m = '[DEPRECATED] ';
  return line.startsWith(m)
    ? { signature: line.slice(m.length), deprecated: true }
    : { signature: line, deprecated: false };
}

/**
 * memberName is the name a member signature declares: the word before "(" for methods and constructors, the last
 * word before "=" or the end for fields. Annotations and generics are skipped.
 */
export function memberName(signature: string): string {
  const s = signature.replace(/@\w+(\([^)]*\))?\s*/g, '');
  const paren = s.indexOf('(');
  const head = (paren < 0 ? (s.split('=')[0] ?? s) : s.slice(0, paren)).trim();
  const words = head.split(/[\s<>,]+/).filter(Boolean);
  return words.at(-1) ?? '';
}

/** words are the request's words worth marking in results (two letters or more). */
export function words(text: string): string[] {
  return [
    ...new Set(
      text
        .toLowerCase()
        .split(/[^\p{L}\p{N}_]+/u)
        .filter((w) => w.length >= 2),
    ),
  ];
}

/** marked splits text into plain and matching parts for <mark>. */
export function marked(text: string, ws: string[]): { text: string; hit: boolean }[] {
  if (!text || ws.length === 0) return [{ text, hit: false }];
  const esc = ws.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  const re = new RegExp(`(${esc.join('|')})`, 'giu');
  return text
    .split(re)
    .filter((p) => p !== '')
    .map((p) => ({ text: p, hit: ws.includes(p.toLowerCase()) }));
}

/** One problem or warning of a code check. */
export interface Finding {
  line?: number;
  problem: string;
  severity?: string;
  did_you_mean?: string[];
  suggest?: string[];
  overloads?: string[];
  exists_in_other_versions?: string[];
}
