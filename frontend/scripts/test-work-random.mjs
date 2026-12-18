import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import ts from 'typescript';

const read = path => fs.readFileSync(new URL(`../src/${path}`, import.meta.url), 'utf8');
const source = read('app/books/page.tsx');
const ast = ts.createSourceFile('books.tsx', source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
const declarations = new Map();
let syncTags;
function visit(node) {
  if (ts.isVariableDeclaration(node) && node.initializer) {
    const name = ts.isArrayBindingPattern(node.name) ? node.name.elements[0].name : node.name;
    declarations.set(name.getText(ast), node.initializer.getText(ast));
  }
  if (ts.isCallExpression(node) && node.expression.getText(ast) === 'useEffect' &&
      node.arguments[0].getText(ast).includes('params.append("tag"')) {
    syncTags = node.arguments[0].getText(ast);
  }
  ts.forEachChild(node, visit);
}
visit(ast);
const compile = code => ts.transpileModule(code, {
  compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS },
}).outputText;
const model = await import('../src/lib/work-model.ts');
const tag = '科幻 + 日常 & #1';
const location = new URL('https://example.invalid/nas/books?tag=' + encodeURIComponent(tag) + '#shelf');
const saved = new Map([['homeFilter:search', '旧词'], ['homeFilter:tags', '["旧标签"]'],
  ['homeFilter:untagged', 'true'], ['homePage', '9']]);
const history = {
  state: { idx: 4 },
  replaceState(state, _, path) { this.state = state; location.href = new URL(path, location).href; },
};
const context = vm.createContext({
  window: { location, history }, URLSearchParams,
  account: 'account', readOnly: false, returning: false, historyEntry: null,
  dashboardSearch: null, filter: () => null,
  localStorage: { getItem: key => key === 'account:mode' ? 'files' : null },
  sessionStorage: { getItem: k => saved.get(k), setItem: (k, v) => saved.set(k, v) },
  useState: init => init(),
});
function init(...names) {
  for (const name of names) {
    assert.ok(declarations.has(name), name);
    context[name] = vm.runInContext(compile(`(${declarations.get(name)})`), context);
  }
}
const shelf = {};
vm.runInNewContext(compile(read('app/books/shelf-model.ts')), { exports: shelf, URLSearchParams });
const mount = () => {
  init('initialParams', 'hasTagLink', 'linkedView', 'requestedSort', 'linkedSort', 'linkedOrder', 'linkedFile', 'fresh', 'mode');
  context.initialPosition = shelf.restorePosition(context.initialParams, { page: 9 }, false);
  init('searchQuery', 'selectedTags', 'untagged', 'currentPage');
};
mount();
assert.equal(context.searchQuery, '');
assert.equal(context.untagged, false);
assert.equal(context.currentPage, 1);
assert.deepEqual([...context.selectedTags], [tag]);
context.selectedTags.push('漫画');
vm.runInContext(compile(`(${syncTags})()`), context);
assert.deepEqual(location.searchParams.getAll('tag'), [tag, '漫画']);
assert.equal(location.hash, '#shelf');
assert.equal(history.state.idx, 4);
const tagReturn = location.href;
location.search = '?view=files&libraryId=n&dir=&focus=a&search=old&tag=old';
mount();
assert.equal(context.searchQuery, '');
assert.deepEqual([...context.selectedTags], []);
location.href = tagReturn;
saved.set('homeFilter:tags', '[]');
mount();
assert.deepEqual([...context.selectedTags], [tag, '漫画']);
let result = [], warning = false, path, query;
Object.assign(context, {
  currentPage: 5, pageSize: 24, debouncedSearch: '猫 月', favoritesOnly: true,
  sortBy: 'addedAt', sortOrder: 'desc', selectedCategory: 'comic', readingStatusFilter: 'reading',
  uncategorized: false, selectedLibraryIds: ['lib'], browseDirectories: true, directory: '',
  picking: false, pickRequest: { current: 0 }, setPicking(value) { context.picking = value; }, locale: 'zh',
  randomWork: null, setRandomWork(work) { context.randomWork = work; }, setPanel(panel) { context.panel = panel; },
  toast: { warning() { warning = true; } }, router: { push(to) { path = to; } },
  buildWorkDetailPath: model.buildWorkDetailPath,
  fetchWorks: async options => { query = options; return { works: result }; },
});
init('shelfQuery', 'pickRandom', 'openRandomWork');
await context.pickRandom();
assert.ok(warning);
assert.equal(context.randomWork, null);
assert.equal(path, undefined);
result = [{ id: '作品 1', title: '第一本' }];
await context.pickRandom();
assert.equal(context.panel, 'random');
assert.equal(context.randomWork, result[0]);
assert.equal(path, undefined, 'Preview the random pick before navigating');
assert.match(source, /onClick=\{openRandomWork\}>\{randomWork\.title\}/);
context.openRandomWork();
assert.equal(path, `/work/${encodeURIComponent('作品 1')}`);
assert.deepEqual(Object.fromEntries(new URLSearchParams(model.buildWorkQuery(query))), {
  search: '猫 月', tags: `${tag},漫画`, favorites: 'true', category: 'comic', readingStatus: 'reading',
  libraryIds: 'lib', dir: '', sortBy: 'random', sortOrder: 'desc', page: '1', pageSize: '1',
});
assert.equal(context.shelfQuery.page, 5);
assert.equal(context.shelfQuery.sortBy, 'addedAt');
result = [{ id: '作品 2', title: '第二本' }];
await context.pickRandom();
assert.equal(query.excludeWorkId, '作品 1');
assert.equal(context.randomWork, result[0]);
const previous = context.randomWork;
result = [{ id: 'stale', title: 'Outdated result' }];
const stale = context.pickRandom();
context.pickRequest.current++;
await stale;
assert.equal(context.randomWork, previous);
assert.equal(context.picking, false);
assert.equal(model.buildWorkQuery({ sortBy: 'random', pageSize: 1, excludeWorkId: 'work/上一本' }),
  'sortBy=random&pageSize=1&excludeWorkId=work%2F%E4%B8%8A%E4%B8%80%E6%9C%AC');
const home = read('app/page.tsx');
assert.match(home, /fetchWorks\(\{ pageSize: 1, page: 1, sortBy: "random", excludeWorkId: pick\.excludeWorkId \}/);
assert.match(home, /setPick\(\{ excludeWorkId: comic\.id \}\)/);
const recentLink = home.match(/recentLink=\{\s*<Link href="([^"]+)"/)?.[1];
assert.equal(recentLink, '/books?view=works&sortBy=addedAt&sortOrder=desc');
history.state = { idx: 1 };
saved.set('account:works:search', '旧搜索');
for (const [href, mode] of [[recentLink, 'works'], ['/books?view=files&sortBy=addedAt&sortOrder=desc', 'files']]) {
  location.href = new URL(href, location).href;
  mount();
  init('sortBy', 'sortOrder');
  assert.equal(context.mode, mode);
  assert.equal(context.fresh, true);
  assert.equal(context.searchQuery, '');
  assert.equal(context.currentPage, 1);
  assert.equal(context.sortBy, 'addedAt');
  assert.equal(context.sortOrder, 'desc');
}
assert.doesNotMatch(home, /Math\.random\(/);
for (const page of [home, read('app/work/[id]/page.tsx')]) {
  assert.match(page, /\/books\?tag=\$\{encodeURIComponent\(/);
}
console.log('Work tag navigation, shelf filters and single random picks passed.');
