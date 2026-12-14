// The language catalog (GET /languages): the languages CodeAtlas has a parser for and their versions. Every form that
// picks a language or a language version offers exactly these; the server checks them again.
import { api } from '../lib/session';

export interface CatalogLanguage {
  id: string;
  name: string;
  versions: string[];
}

const state = $state<{ items: CatalogLanguage[] }>({ items: [] });
let loading: Promise<CatalogLanguage[]> | null = null;

/** loadLanguages fetches the catalog once per page; a failed load is tried again next time. */
export function loadLanguages(): Promise<CatalogLanguage[]> {
  loading ??= api
    .get<{ items: CatalogLanguage[] }>('/languages')
    .then((p) => {
      state.items = p.items;
      return p.items;
    })
    .catch((e: unknown) => {
      loading = null;
      throw e;
    });
  return loading;
}

/** The catalog as loaded so far (empty until loadLanguages answers). */
export const catalog = {
  get items(): readonly CatalogLanguage[] {
    return state.items;
  },
};

/** versionsOf lists the versions of a language, oldest first. */
export function versionsOf(language: string): string[] {
  return state.items.find((l) => l.id === language)?.versions ?? [];
}

/** languageLabel names a stored language with an optional version: "Java 17", "C#". */
export function languageLabel(id: string, version?: string | null): string {
  const name = state.items.find((l) => l.id === id)?.name ?? id;
  return version ? `${name} ${version}` : name;
}

/** Said wherever someone might look for a way to add a language. */
export const parserNote =
  'Languages come with their parser: a new language arrives with an update of CodeAtlas, not through a form.';
