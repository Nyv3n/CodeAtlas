// Member search (GET /members?q=) for the pickers that grant, share or hand over: members, and allow-listed people
// who have not signed in yet. Those have no account (id null) and can be picked only after their first sign-in.
import { api } from '../lib/session';

export interface Candidate {
  id: number | null;
  email: string;
  name: string;
  signed_in: boolean;
}

/** A candidate that can be picked now: a member with an account. */
export type Member = Candidate & { id: number };

export function pickable(c: Candidate): c is Member {
  return c.signed_in && c.id !== null;
}

/** What a picker says next to a person who has not signed in yet. */
export const notSignedInYet = 'Not signed in yet: can be added after their first sign-in.';

/** findMembers searches by part of a name or an email (case-insensitive). */
export async function findMembers(q: string): Promise<Candidate[]> {
  return (await api.get<{ items: Candidate[] }>(`/members?q=${encodeURIComponent(q)}`)).items;
}
