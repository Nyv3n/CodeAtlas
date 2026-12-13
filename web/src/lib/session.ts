// The API client and the signed-in person. The kit's session store holds the account and the CSRF token from
// GET /api/v1/me; every unsafe request sends that token, and a 401 from any request ends the session here.
import { createClient } from '@webmcp-kit/ui/lib/api';
import { clearSession, loadSession, session } from '@webmcp-kit/ui/lib/session.svelte';

export const api = createClient({
  fetch: (input, init) => globalThis.fetch(input, init),
  onUnauthorized: () => clearSession(),
  csrf: () => session.csrfToken,
});

/** start loads the session once at start-up. */
export function start(): Promise<void> {
  return loadSession(api);
}

/** signOut ends the session on the server, then forgets it here. */
export async function signOut(): Promise<void> {
  try {
    await api.post('/auth/logout');
  } finally {
    clearSession();
  }
}

export { session };
