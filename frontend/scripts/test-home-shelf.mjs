import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
import ts from 'typescript';

const read = path => fs.readFileSync(new URL(`../src/${path}`, import.meta.url), 'utf8');
const storage = new Map();
const window = Object.assign(new EventTarget(), {
  __NOWEN_READER_CONFIG__: { basePath: '/nas/' },
  localStorage: { getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value) },
});
const modules = { react: {}, '@/hooks/useWorks': {}, '@/hooks/useComicList': {} };
function load(name, source = read(`${name.slice(2)}.ts`)) {
  const exports = {};
  const result = ts.transpileModule(source, {
    fileName: name === '@/app/page' ? 'page.tsx' : 'test.ts',
    compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  });
  vm.runInNewContext(result.outputText, { exports, window, Event, URLSearchParams, require: id => modules[id] });
  modules[name] = exports;
  return exports;
}
load('@/lib/base-path');
load('@/lib/work-model');
load('@/lib/reader/workFolio');
load('@/lib/progress');
const { coverSource, shelfPositions, depthPositions, selectContinueReading } = load('@/components/home/dashboard-shelf');
const { readShelfLayout, saveShelfLayout } = load('@/components/home/shelf-preference');
assert.equal(coverSource('/api/comics/a/thumbnail'), '/nas/api/comics/a/thumbnail');
assert.equal(coverSource('/nas/api/cover'), '/nas/api/cover');
assert.equal(readShelfLayout('a'), 'stacked');
assert.equal(saveShelfLayout('a', 'depth'), true);
assert.equal(readShelfLayout('b'), 'stacked');
window.__NOWEN_READER_CONFIG__.basePath = '/other';
assert.equal(readShelfLayout('a'), 'stacked');
window.__NOWEN_READER_CONFIG__.basePath = '/nas';
assert.equal(load('@/components/home/shelf-preference').readShelfLayout('a'), 'depth');
assert.equal(saveShelfLayout('a', 'stacked'), true);
assert.equal(readShelfLayout('a'), 'stacked');
storage.set([...storage.keys()][0], 'bad');
assert.equal(readShelfLayout('a'), 'stacked');
Object.defineProperty(window, 'localStorage', { get() { throw new Error('blocked'); } });
assert.equal(saveShelfLayout('a', 'depth'), false);
assert.equal(readShelfLayout('a'), 'stacked');

for (let count = 1; count <= 8; count++) {
  for (let active = 0; active < count; active++) {
    const stack = shelfPositions(count, active);
    assert.equal(stack[active], 4);
    assert.equal(new Set(stack).size, count);
    const depth = depthPositions(count, active);
    const radius = Math.min(count - 1, 3);
    assert.equal(depth.length, 1 + 2 * radius);
    assert.equal(depth[radius].index, active);
    depth.forEach(({ index, offset }, i) => {
      assert.equal(offset, i - radius);
      assert.equal(index, (active + offset + count) % count);
    });
  }
}
const edition = { id: 'ed2', comicId: 'other', startPage: 90, pageCount: 12, displayLabel: '第 3 话' };
const work = {
  id: 'series', title: '作品', pageCount: 50, lastReadAt: '2026-03-01', readingStatus: 'reading',
  continueComicId: 'other', continueUnitId: 'ed2', continuePage: 94,
  units: [{ id: 'ed1', comicId: 'first', startPage: 0, pageCount: 50, editions: [edition] }],
};
const novel = { id: 'n', type: 'novel', lastReadAt: '2026-04-01', lastReadPage: 2, pageCount: 10 };
const items = selectContinueReading([work, { ...work, id: 'done', readingStatus: 'finished' }],
  [novel, { ...novel, id: 'done2', lastReadPage: 9 }]);
assert.deepEqual(Array.from(items, item => item.id), ['n', 'series']);
assert.equal(items[0].readHref, '/novel/n');
assert.equal(items[0].position.page, 3);
assert.equal(items[1].work, work);
assert.equal(items[1].readHref, '/reader/other?page=94&workId=series&unitId=ed2');
assert.deepEqual({ ...items[1].position }, { page: 5, count: 12, title: '第 3 话' });
assert.equal(selectContinueReading(Array.from({ length: 10 }, (_, id) => ({ ...work, id })), []).length, 8);
// Render just the home pick with the real work model and no network or account access.
load('@/lib/nsfw');
const jsx = (tag, props) => ({ tag, ...props });
modules['react/jsx-runtime'] = { jsx, jsxs: jsx };
modules['lucide-react'] = {};
modules['next/link'] = { default: 'a' };
modules['@/components/NSFWCoverGuard'] = { default: 'cover' };
modules['@/lib/i18n'] = {
  useLocale: () => ({ locale: 'zh-CN' }),
  useTranslation: () => ({ dashboard: { continueAction: '继续阅读', pages: '页' }, comicDetail: { startReading: '开始阅读' } }),
};
modules['@/hooks/useReaderOptions'] = {};
const { RandomPick } = load('@/app/page', `${read('app/page.tsx')}\nexport { RandomPick };`);
function renderPick(book, progressTracking = true, loaded = true) {
  modules['@/hooks/useReaderOptions'].useReaderOptions = (_, libraryId) => {
    assert.equal(libraryId, book.libraryId);
    return { loaded, options: { progressTracking } };
  };
  const state = [book, {}, false, false];
  Object.assign(modules.react, { useMemo: fn => fn(), useEffect() {}, useState: () => [state.shift()] });
  const tree = RandomPick({ hideNSFW: true, canShuffle: true });
  function nodes(node) {
    if (!node || typeof node !== 'object') return [];
    if (Array.isArray(node)) return node.flatMap(nodes);
    return [node, ...nodes(node.children)];
  }
  const all = nodes(tree);
  return name => all.find(node => node.className?.split(' ').includes(name));
}
const pick = { ...work, libraryId: 'lib', itemCount: 2, description: '  真实简介  ', coverComicId: 'cover' };
let card = renderPick(pick);
assert.equal(card('ds-book-link').href, '/work/series');
assert.equal(card('ds-text-link').children.at(-1), '换一本');
assert.equal(card('ds-pick-description').children, '真实简介');
assert.equal(card('ds-pick-read').href, '/reader/other?page=94&workId=series&unitId=ed2');
assert.equal(card('ds-pick-read').children.at(-1), '继续阅读');
card = renderPick(pick, false);
assert.equal(card('ds-pick-read').href, '/reader/other?page=90&workId=series&unitId=ed2');
assert.equal(card('ds-pick-read').children.at(-1), '开始阅读');
assert.equal(renderPick(pick, true, false)('ds-pick-read'), undefined);
const fresh = { id: 'new', libraryId: 'lib', title: '长书名'.repeat(80), description: '  ', units: [edition] };
card = renderPick(fresh);
assert.equal(card('ds-book-link').title, fresh.title);
assert.equal(card('ds-pick-description'), undefined);
assert.equal(card('ds-pick-read').href, '/reader/other?page=90&workId=new&unitId=ed2');
assert.equal(card('ds-pick-read').children.at(-1), '开始阅读');
assert.equal(renderPick({ ...fresh, units: [] })('ds-pick-read'), undefined);
card = renderPick({ ...pick, tags: [{ name: 'NSFW' }] });
assert.equal(card('ds-pick-description'), undefined);
assert.equal(card('ds-tags'), undefined);
console.log('Home shelf layouts, account preferences, random pick and edition resume passed.');
