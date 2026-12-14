// The routes of the interface. Every screen of docs/gui-spec.md has one; `nav` says which main item it belongs to.
import type { IconName } from '@webmcp-kit/ui';
import { href, type RouteDef } from '@webmcp-kit/ui/lib/router';

export const routes: RouteDef[] = [
  { name: 'libraries', pattern: '/' },
  { name: 'libraries', pattern: '/libraries' },
  { name: 'library', pattern: '/libraries/:id' },
  { name: 'projects', pattern: '/projects' },
  { name: 'project', pattern: '/projects/:id' },
  { name: 'search', pattern: '/explore' },
  { name: 'search', pattern: '/explore/search' },
  { name: 'browse', pattern: '/explore/browse' },
  { name: 'entry', pattern: '/explore/entry' },
  { name: 'check', pattern: '/explore/check' },
  { name: 'versions', pattern: '/explore/versions' },
  { name: 'account', pattern: '/account' },
  { name: 'device', pattern: '/device' },
  { name: 'authorize', pattern: '/authorize' },
  { name: 'members', pattern: '/admin/members' },
  { name: 'hosts', pattern: '/admin/hosts' },
  { name: 'audit', pattern: '/admin/audit' },
  { name: 'usage', pattern: '/admin/usage' },
  { name: 'backup', pattern: '/admin/backup' },
];

export const nav: { id: string; label: string; icon: IconName; href: string }[] = [
  { id: 'libraries', label: 'Libraries', icon: 'library', href: href('libraries') },
  { id: 'projects', label: 'Projects', icon: 'folder-tree', href: href('projects') },
  { id: 'explore', label: 'Explore', icon: 'scan-search', href: href('explore') },
];

/** The main navigation item each route belongs to. */
export const navOf: Record<string, string> = {
  libraries: 'libraries',
  library: 'libraries',
  projects: 'projects',
  project: 'projects',
  search: 'explore',
  browse: 'explore',
  entry: 'explore',
  check: 'explore',
  versions: 'explore',
};

/** The explore screens, shown as tabs on each of them. Entry belongs to Browse. */
export const explorePages: { id: string; label: string; icon: IconName; href: string }[] = [
  { id: 'search', label: 'Search', icon: 'search', href: href('explore', 'search') },
  { id: 'browse', label: 'Browse', icon: 'book-open', href: href('explore', 'browse') },
  { id: 'check', label: 'Check code', icon: 'code', href: href('explore', 'check') },
  { id: 'versions', label: 'Versions', icon: 'git-compare', href: href('explore', 'versions') },
];

export const adminPages: { id: string; label: string; icon: IconName; href: string }[] = [
  { id: 'members', label: 'Members', icon: 'users', href: href('admin', 'members') },
  { id: 'hosts', label: 'Source hosts', icon: 'server', href: href('admin', 'hosts') },
  { id: 'audit', label: 'Audit log', icon: 'history', href: href('admin', 'audit') },
  { id: 'usage', label: 'Usage', icon: 'chart-column', href: href('admin', 'usage') },
  { id: 'backup', label: 'Backup', icon: 'shield', href: href('admin', 'backup') },
];
