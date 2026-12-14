// Changing a library's visibility (administrators only, FR rule): the same confirmation and request wherever an
// administrator finds the control (Administration: libraries, and the library's Manage tab).
import { confirmAction, errorText, toast } from '@webmcp-kit/ui';
import { api } from '../lib/session';

export interface VisibilityTarget {
  id: number;
  name: string;
  visibility: 'private' | 'global' | string;
}

/** toggleVisibility asks, then switches private and global; true when the library changed. */
export async function toggleVisibility(l: VisibilityTarget): Promise<boolean> {
  const to = l.visibility === 'global' ? 'private' : 'global';
  const ok = await confirmAction({
    title: to === 'global' ? 'Make library global' : 'Make library private',
    question: `Make {} ${to}?`,
    object: l.name,
    consequence:
      to === 'global'
        ? 'Every member can then read it and add it to their projects.'
        : 'Members without a grant lose read access, and their projects stop finding it.',
    severity: 'warning',
    confirm: to === 'global' ? 'Make global' : 'Make private',
    icon: to === 'global' ? 'users' : 'lock',
  });
  if (!ok) return false;
  try {
    await api.post(`/admin/libraries/${l.id}/visibility`, { visibility: to });
    toast(`${l.name} is now ${to}.`);
    return true;
  } catch (e) {
    toast(errorText(e), 'error');
    return false;
  }
}
