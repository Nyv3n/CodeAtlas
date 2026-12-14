// Archive upload: the body is the archive itself (application/zip or application/gzip), not JSON, so it bypasses the
// JSON client but sends the same CSRF token and turns a problem answer into the same ApiError.
import { ApiError, type Problem } from '@webmcp-kit/ui';
import { clearSession, session } from '@webmcp-kit/ui/lib/session.svelte';

/** archiveType is the content type for an archive file name, or null when it is neither zip nor tar.gz. */
export function archiveType(name: string): string | null {
  const n = name.toLowerCase();
  if (n.endsWith('.zip') || n.endsWith('.jar')) return 'application/zip';
  if (n.endsWith('.tar.gz') || n.endsWith('.tgz')) return 'application/gzip';
  return null;
}

/** uploadArchive sends a release archive; the answer is `{job}` (202). */
export async function uploadArchive(
  library: number,
  version: string,
  file: File,
  languageVersion = '',
): Promise<{ job: number }> {
  const type = archiveType(file.name);
  if (!type) throw new ApiError(415, null, 'Choose a .zip or .tar.gz file.');
  const q = languageVersion ? `?language_version=${encodeURIComponent(languageVersion)}` : '';
  const path = `/api/v1/libraries/${library}/releases/${encodeURIComponent(version)}/archive${q}`;
  let res: Response;
  try {
    res = await fetch(path, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': type, Accept: 'application/json', 'X-CSRF-Token': session.csrfToken ?? '' },
      body: file,
    });
  } catch (e) {
    throw new ApiError(0, null, `Network error: ${(e as Error).message}`);
  }
  const body = (await res.json().catch(() => null)) as unknown;
  if (res.status === 401) clearSession();
  if (!res.ok) {
    const p = body as Problem | null;
    throw new ApiError(res.status, p, p?.detail ?? p?.title ?? `HTTP ${res.status}`);
  }
  return body as { job: number };
}
