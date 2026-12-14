// The active view (FR-038): "everything I can read", or one project, whose agent scope the explore screens then use
// exactly. Kept for the browser tab session (sessionStorage), not on the server.
const KEY = 'codeatlas-view';

function stored(): number | null {
  try {
    const v = Number(sessionStorage.getItem(KEY));
    return Number.isInteger(v) && v > 0 ? v : null;
  } catch {
    return null;
  }
}

export const view = $state<{ project: number | null }>({ project: stored() });

/** setView chooses a project (or null: everything) for the explore screens. */
export function setView(project: number | null): void {
  view.project = project;
  try {
    if (project === null) sessionStorage.removeItem(KEY);
    else sessionStorage.setItem(KEY, String(project));
  } catch {
    // storage refused: the choice lasts until reload
  }
}

/** viewQuery is the `project` parameter of retrieval requests ("" for everything). */
export function viewQuery(): string {
  return view.project === null ? '' : String(view.project);
}

/** withView adds the active view to a retrieval path's query (GET) as `project=`. */
export function withView(path: string, query: Record<string, string> = {}): string {
  const q = new URLSearchParams(Object.entries(query).filter(([, v]) => v !== ''));
  if (view.project !== null) q.set('project', String(view.project));
  const s = q.toString();
  return s ? `${path}?${s}` : path;
}
