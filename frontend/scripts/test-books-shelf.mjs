import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import ts from 'typescript';

const source = fs.readFileSync(new URL('../src/app/books/shelf-model.ts', import.meta.url), 'utf8');
const model = {};
vm.runInNewContext(ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS },
}).outputText, { exports: model, URLSearchParams });
const { catalogQuery, fileBadge, shelfFilePath, resolvedDirectory, restorePosition, shelfKey, shelfSource } = model;
const libraries = [{ id: 'n', type: 'novel' }, { id: 'c', type: 'comic' }];
assert.equal(shelfSource('works', ['n'], libraries).view, 'editions');
assert.equal(shelfSource('works', [], libraries.slice(0, 1)).view, 'editions');
assert.equal(shelfSource('files', ['n'], libraries).view, 'files');
assert.equal(shelfSource('works', ['c'], libraries).view, undefined);
assert.equal(shelfSource('files', ['n', 'c'], libraries).libraryId, undefined);
assert.equal(shelfSource('works', ['gone'], libraries).libraryId, undefined);
const key = shelfKey('/nas', 'u', ['c', 'n'], 'works');
assert.equal(key, shelfKey('/nas', 'u', ['n', 'c'], 'works'));
for (const other of [['/other', 'u', ['c', 'n'], 'works'], ['/nas', 'v', ['c', 'n'], 'works'],
  ['/nas', 'u', ['n'], 'works'], ['/nas', 'u', ['c', 'n'], 'files']]) assert.notEqual(key, shelfKey(...other));

const saved = { browse: true, directory: 'A/B', page: 7, directoryPage: 4 };
const restore = (query, single = true) => ({ ...restorePosition(new URLSearchParams(query), saved, single) });
assert.deepEqual(restore(''), saved);
assert.deepEqual(restore('', false), { browse: false, directory: '', page: 7, directoryPage: 1 });
assert.deepEqual(restore('view=files&libraryId=n&dir=&focus=x'), { browse: true, directory: '', page: 1, directoryPage: 1 });
assert.deepEqual(restore('view=files&libraryId=n&dir=中%2F%2B&focus=x&page=8&dirPage=3'), {
  browse: true, directory: '中/+', page: 8, directoryPage: 3,
});
assert.deepEqual(restore('tag=星空'), { browse: false, directory: '', page: 1, directoryPage: 1 });
assert.equal(restore('page=-1').page, 1);
assert.deepEqual({ ...resolvedDirectory('A/B', { parent: 'A', page: 2, totalPages: 2 }) }, { directory: 'A', changed: true, page: 2 });
assert.deepEqual({ ...resolvedDirectory('A/B', { parent: '', page: 0, totalPages: 0 }) }, { directory: '', changed: true, page: 1 });
assert.equal(resolvedDirectory('A', { parent: 'A', page: 7, totalPages: 3 }).page, 3);

const options = { libraryIds: ['c', 'n'], page: 6, pageSize: 24, search: '科幻+漫画', tags: ['旧标签'], favoritesOnly: true };
const query = new URLSearchParams(catalogQuery('files', options));
assert.deepEqual(Object.fromEntries(query), { view: 'files', page: '6', pageSize: '24', search: '科幻+漫画', libraryIds: 'c,n', sortBy: 'title', sortOrder: 'asc' });
assert.equal(new URLSearchParams(catalogQuery('editions', { ...options, directory: '' })).get('dir'), '');
const focus = new URLSearchParams(catalogQuery('files', { ...options, directory: '目录 #1' }, 'id+2'));
assert.equal(focus.get('focus'), 'id+2');
assert.equal(focus.get('dir'), '目录 #1');
assert.equal(focus.has('search'), false);
assert.equal(focus.get('page'), '1');
const file = { id: 'a/b', type: 'comic', lastReadPage: 32 };
assert.equal(shelfFilePath(file), '/comic/a%2Fb');
assert.equal(shelfFilePath({ ...file, workId: 'w' }), '/work/w');
assert.equal(shelfFilePath({ ...file, type: 'novel' }), '/novel/a%2Fb');
assert.equal(shelfFilePath({ ...file, workId: 'w+2', unitId: 'u #1' }), '/work/w%2B2?comicId=a%2Fb&unitId=u+%231');
assert.equal(shelfFilePath({ ...file, id: 'c115_12', workId: 'cloud', unitId: 'u' }), '/work/cloud?comicId=c115_12&unitId=u');
const card = fs.readFileSync(new URL('../src/components/ComicCard.tsx', import.meta.url), 'utf8');
const shelf = card.slice(card.indexOf('if (shelf) {'), card.indexOf('if (viewMode === "list") {'));
assert.match(shelf, /const detail = getDetailUrl\(comic\);/);
assert.equal(shelf.match(/href=\{detail\}/g)?.length, 2, 'Both cover and title should open the detail page');
assert.match(shelf, /className="shelf-work-cover" href=\{detail\}/);
assert.match(shelf, /className="shelf-work-title"[^]*?<Link href=\{detail\}/);
assert.doesNotMatch(shelf, /fileBadge|comic\.pageCount/);
assert.equal(fileBadge({ fileCount: 3, formats: ['epub', 'EPUB', 'txt'] }), '3 个文件 · EPUB / TXT');
assert.equal(fileBadge({ itemCount: 30 }), '');

// Render the shelf and its work card in memory, with no effects, browser storage or network.
const book = { id: 'w', libraryId: 'c', title: '长书名'.repeat(30), author: '作者', detailHref: '/work/w',
  coverUrl: '/cover', coverAspectRatio: 0.75, tags: ['科幻'], rating: 5, isFavorite: true, units: [] };
const storage = new Map();
const location = { search: '' };
const jsx = (tag, props) => ({ tag, ...props });
const modules = {
  'react/jsx-runtime': { jsx, jsxs: jsx },
  react: {
    memo: fn => fn, useMemo: fn => fn(), useCallback: fn => fn, useEffect() {}, useRef: current => ({ current }),
    useState: init => [typeof init === 'function' ? init() : init, () => {}],
  },
  './shelf-model': model,
  '@/lib/base-path': { getBasePath: () => '/nas' },
  '@/lib/auth-context': { useAuth: () => ({ user: { role: 'admin' } }) },
  '@/lib/i18n': { useLocale: () => ({ locale: 'zh-CN' }), useTranslation: () => ({
    home: {}, dashboard: {}, navbar: {}, common: {}, categoryFilter: {}, tagFilter: {}, comicDetail: {}, comicCard: {}, batch: {},
  }) },
  '@/lib/nsfw': { isNSFW: () => false },
  '@/lib/work-model': { workToComic: item => item },
  '@/lib/reader/workFolio': { shelfQuantity: () => ({ unitCount: 2, unitLabel: '卷' }) },
  '@/hooks/useWorks': { useWorks: (_, enabled) => ({ works: enabled ? [book] : [], total: 1, totalPages: 1 }) },
  './useShelfFiles': { useShelfFiles: query => ({ files: query ? [book] : [], total: 1, totalPages: 1 }) },
  '@/hooks/useComics': { useCategories: () => ({ categories: [] }) },
  '@/hooks/usePrivacyMode': { usePrivacyMode: () => ({}) },
  '@/hooks/useDrive115Visible': { useDrive115Visible() {} },
  '@/hooks/useAIStatus': { useAIStatus: () => ({}) },
  '@/components/Toast': { useToast() {} },
  'next/navigation': { useRouter() {} },
};
function load(code) {
  const exports = {};
  const result = ts.transpileModule(code, { fileName: 'shelf.tsx', compilerOptions: {
    target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX,
  } });
  vm.runInNewContext(result.outputText, { exports, URLSearchParams, window: { history: {}, location },
    localStorage: { getItem: key => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value) },
    sessionStorage: { getItem: () => null }, require: id => modules[id] ?? { default: id },
  });
  return exports;
}
function nodes(node) {
  if (!node || typeof node !== 'object') return [];
  if (Array.isArray(node)) return Array.from(node).flatMap(nodes);
  return [node, ...nodes(node.children)];
}
const { Shelf } = load(fs.readFileSync(new URL('../src/app/books/page.tsx', import.meta.url), 'utf8') + '\nexport { Shelf };');
const ComicCard = load(card).default;
function render(account = 'u', search = '') {
  location.search = search;
  const tree = nodes(Shelf({ account, initialLibraries: libraries, initialSize: 24 }));
  const buttons = nodes(tree.find(n => n['aria-label'] === '书架视图')).filter(n => n.tag === 'button');
  const labels = buttons.map(b => b.children.at(-1));
  assert.equal(buttons.filter(b => b['aria-pressed']).length, 1);
  const selected = labels[buttons.findIndex(b => b['aria-pressed'])];
  const layout = selected === '列表' ? 'list' : 'grid';
  assert.ok(tree.some(n => n.className === `library-card-${layout}`));
  const props = tree.find(n => n.tag === '@/components/ComicCard' || n.tag === './ShelfFileCard');
  return { props, labels, selected, choose: label => buttons[labels.indexOf(label)].onClick() };
}
assert.equal(render().selected, '立体');
storage.set('viewMode', 'list');
assert.equal(render().selected, '列表');
storage.set('viewMode', 'grid');
const original = render();
assert.deepEqual(original.labels, ['立体', '平面', '列表']);
assert.equal(original.selected, '立体');
original.choose('平面');
const flat = render();
assert.equal(flat.selected, '平面');
assert.equal(render('another').selected, '立体');
const files = render('u', '?view=files');
assert.deepEqual(files.labels, ['网格', '列表']);
assert.equal(files.props.viewMode, 'grid');
files.choose('列表');
assert.equal(render('u', '?view=works&libraryId=n').props.viewMode, 'list');
assert.equal(render().selected, '平面');
flat.choose('列表');
const list = render();
assert.equal(list.selected, '列表');
for (const [view, mode] of [[original, 'grid'], [flat, 'flat'], [list, 'list']]) {
  const items = nodes(ComicCard(view.props));
  const has = name => items.some(n => n.className?.split(' ').includes(name));
  assert.ok(has(`shelf-work--${mode}`));
  assert.equal(has('shelf-work-binding'), mode === 'grid');
  assert.equal(has('shelf-work-favorite'), mode === 'list');
  assert.equal(has('shelf-work-score'), mode !== 'flat');
  assert.equal(has('shelf-work-quantity'), mode !== 'flat');
  assert.equal(items.some(n => n.children === book.author), mode === 'flat');
  assert.deepEqual(items.filter(n => n.href).map(n => n.href), [book.detailHref, book.detailHref]);
}
const event = { preventDefault() {}, stopPropagation() {} };
let contextBook;
const flatCard = ComicCard({ ...flat.props, onContextMenu: (_, comic) => { contextBook = comic; } });
flatCard.onContextMenu(event);
assert.equal(contextBook, book);
assert.ok(nodes(flatCard).some(n => n.tag === '@/components/NSFWCoverGuard' && n.src === book.coverUrl));
const blank = nodes(ComicCard({ ...flat.props, comic: { ...book, author: '  ' } }));
assert.equal(blank.some(n => n.tag === 'p'), false);
assert.equal(blank.find(n => n.className === 'shelf-work-volume').style?.aspectRatio, undefined, 'Source proportions must not override the fixed shelf frame');
let selectedId;
const batch = nodes(ComicCard({ ...flat.props, batchMode: true, isSelected: true, onSelect: id => { selectedId = id; } }));
assert.ok(!batch.some(n => n.href));
const select = batch.find(n => n.className === 'shelf-work-select');
assert.equal(select['aria-pressed'], true);
select.onClick(event);
assert.equal(selectedId, book.id);
console.log('Shelf sources, positions, directories, queries, view preferences, work cards and selection passed.');
