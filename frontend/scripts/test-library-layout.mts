import assert from 'node:assert/strict';
import { availableFolders, folderChange, folderMode, inheritedRule, sameChange, type LibraryRules } from '../src/lib/library-layout.ts';

const layout: LibraryRules = {
  depth: 2, editionScope: 'library',
  folders: [
    ...['', '.', '/', './', '\\', '../outside'].map(path => ({ path, files: 4, mode: 'auto' as const })),
    { path: '漫画', files: 4, mode: 'single' },
    { path: '漫画/Arc A', files: 2, mode: 'single', reason: '继承上级' },
    { path: '漫画/Arc B', files: 2, mode: 'separate' },
  ],
  folderRules: { '漫画': 'single', '漫画/Arc B': 'separate' },
};
const [parent, a, b] = availableFolders(layout);
assert.equal(availableFolders(layout).length, 3);
assert.deepEqual(availableFolders(layout, ' arc a '), [a]);
assert.equal(folderMode(layout, a), 'auto');
assert.deepEqual(inheritedRule(layout, a), { path: '漫画', mode: 'single' });
assert.equal(inheritedRule(layout, b), undefined);
assert.deepEqual(inheritedRule(layout, { ...a, path: '漫画/Arc B/卷一' }), { path: b.path, mode: 'separate' });
assert.equal(folderMode({ ...layout, folderRules: undefined }, b), 'separate');
assert.equal(folderChange(layout, { path: a.path, mode: 'auto' }), null);
assert.equal(folderChange(layout, parent), null);
for (const path of ['/', '.', '', '漫画/不存在']) assert.equal(folderChange(layout, { path, mode: 'single' }), null);
const folder = { path: b.path, mode: 'auto' as const };
const clear = folderChange(layout, folder)!;
assert.deepEqual(clear, { depth: 2, editionScope: 'library', folder });
assert.deepEqual(layout.folderRules, { '漫画': 'single', '漫画/Arc B': 'separate' });
assert.equal(sameChange(clear, layout), false);
assert.equal(sameChange(clear, { ...clear, folder: { ...folder, path: a.path } }), false);
assert.equal(sameChange(clear, { ...clear, folder: { ...folder, mode: 'single' } }), false);
assert.equal(sameChange(clear, { ...clear }), true);
assert.deepEqual(folderChange({ ...layout, depth: 0, editionScope: 'directory' }, folder), { depth: 0, editionScope: 'directory', folder });
assert.equal(folderChange({ ...layout, folders: [parent, a] }, folder), null);
console.log('Folder selection, explicit settings, clearing and preview matching passed');
