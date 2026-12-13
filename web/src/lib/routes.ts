// The routes of the interface. Screens arrive with their stories; the shell knows every top-level page.
import type { IconName } from '@webmcp-kit/ui';
import { href, type RouteDef } from '@webmcp-kit/ui/lib/router';

export const routes: RouteDef[] = [
  { name: 'libraries', pattern: '/' },
  { name: 'libraries', pattern: '/libraries' },
  { name: 'projects', pattern: '/projects' },
  { name: 'explore', pattern: '/explore' },
  { name: 'account', pattern: '/account' },
  { name: 'members', pattern: '/admin/members' },
  { name: 'hosts', pattern: '/admin/hosts' },
  { name: 'audit', pattern: '/admin/audit' },
  { name: 'usage', pattern: '/admin/usage' },
];

export const nav: { id: string; label: string; icon: IconName; href: string }[] = [
  { id: 'libraries', label: 'Libraries', icon: 'library', href: href('libraries') },
  { id: 'projects', label: 'Projects', icon: 'folder-tree', href: href('projects') },
  { id: 'explore', label: 'Explore', icon: 'scan-search', href: href('explore') },
];

export const adminPages: { id: string; label: string; icon: IconName; href: string }[] = [
  { id: 'members', label: 'Members', icon: 'users', href: href('admin', 'members') },
  { id: 'hosts', label: 'Source hosts', icon: 'server', href: href('admin', 'hosts') },
  { id: 'audit', label: 'Audit log', icon: 'history', href: href('admin', 'audit') },
  { id: 'usage', label: 'Usage', icon: 'chart-column', href: href('admin', 'usage') },
];

export const pageLabels: Record<string, string> = Object.fromEntries(
  [...nav, ...adminPages, { id: 'account', label: 'Account' }].map((n) => [n.id, n.label]),
);
