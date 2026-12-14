// The API client and the signed-in person. The kit's session store holds the account and the CSRF token from
// GET /api/v1/me; every unsafe request sends that token, and a 401 from any request ends the session here.
import { createClient } from '@webmcp-kit/ui/lib/api';
import { clearSession, loadSession, session } from '@webmcp-kit/ui/lib/session.svelte';

export const api = createClient({
  onUnauthorized: () => clearSession(),
  csrf: () => session.csrfToken,
});

/** start loads the session once at start-up. */
export function start(): Promise<void> {
  return loadSession(api);
}

// The kit's sign-in routes live at the site root (POST /auth/logout), not under /api/v1.
const auth = createClient({
  base: '',
  onUnauthorized: () => clearSession(),
  csrf: () => session.csrfToken,
});

/**
 * signOut ends the session on the server, then forgets it here. When the server does not confirm, the person
 * stays signed in (the session cookie is still valid) and the error is thrown to the caller.
 */
export async function signOut(): Promise<void> {
  await auth.post('/auth/logout');
  clearSession();
}

export { session };
