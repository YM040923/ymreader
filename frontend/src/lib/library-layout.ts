export type Rule = { depth: number; editionScope: 'directory' | 'library' | 'global' };
export type FolderRule = { path: string; mode: 'auto' | 'single' | 'separate' };
export type LayoutChange = Rule & { folder?: FolderRule };
type Folder = FolderRule & { files: number; reason?: string };
export type LibraryRules = Rule & {
  folders: Folder[];
  folderRules?: Record<string, 'single' | 'separate'>;
};

export function availableFolders(layout: LibraryRules, query = '') {
  const search = query.trim().toLowerCase();
  return (layout.folders ?? []).filter(({ path }) => {
    const parts = path.trim().split(/[\\/]/);
    return parts.some(part => part && part !== '.') && !parts.includes('..') && path.toLowerCase().includes(search);
  });
}

// Only explicit settings can be cleared. An inherited setting isn't a rule on the child.
export function folderMode(layout: LibraryRules, folder: Folder): FolderRule['mode'] {
  const rules = layout.folderRules;
  if (!rules) return folder.mode;
  return Object.prototype.hasOwnProperty.call(rules, folder.path) ? rules[folder.path] : 'auto';
}

export function inheritedRule(layout: LibraryRules, folder: Folder) {
  if (folderMode(layout, folder) !== 'auto') return;
  let parent = folder.path;
  while (parent.includes('/')) {
    parent = parent.slice(0, parent.lastIndexOf('/'));
    const mode = layout.folderRules?.[parent];
    if (mode === 'single' || mode === 'separate') return { path: parent, mode };
  }
}

// A folder edit must use the saved library settings, including after a 409 refresh.
export function folderChange(layout: LibraryRules, folder: FolderRule): LayoutChange | null {
  const current = availableFolders(layout).find(item => item.path === folder.path);
  if (!current || folderMode(layout, current) === folder.mode) return null;
  return { depth: layout.depth, editionScope: layout.editionScope, folder: { path: current.path, mode: folder.mode } };
}

export function sameChange(a: LayoutChange, b: LayoutChange) {
  return a.depth === b.depth && a.editionScope === b.editionScope &&
    a.folder?.path === b.folder?.path && a.folder?.mode === b.folder?.mode;
}
