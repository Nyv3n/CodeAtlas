// What every screen receives from the shell: the route's path parameters and its query (after "?").
export interface PageProps {
  params: Record<string, string>;
  /** The route's query, e.g. "tab=access"; read it with new URLSearchParams(query). */
  query: string;
}
