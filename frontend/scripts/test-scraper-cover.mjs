import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import ts from "typescript";

const types = readFileSync(
  new URL("../src/lib/stores/scraper-types.ts", import.meta.url),
  "utf8",
);
const page = readFileSync(
  new URL("../src/app/scraper/page.tsx", import.meta.url),
  "utf8",
);
const detailPanel = readFileSync(
  new URL("../src/components/scraper/DetailPanel.tsx", import.meta.url),
  "utf8",
);
const libraryActions = readFileSync(
  new URL("../src/lib/stores/library-actions.ts", import.meta.url),
  "utf8",
);

assert.match(types, /entityId\?:\s*string/);
const read = path => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
const cover = read("components/scraper/ScraperCover.tsx");
const batch = read("lib/stores/scraper-batch-actions.ts");
for (const source of [page, detailPanel, libraryActions, cover, batch]) {
  assert.doesNotMatch(source, /\/api\/placeholder|currentTarget\.src\s*=|icon-192/);
}
assert.equal(page.match(/<ScraperCover /g)?.length, 3);
assert.match(detailPanel, /<ScraperCover /);
assert.match(page, /key: "skipped"/);
assert.match(page, /<MetadataSearch comicId=\{item\.entityId\} entityType=\{item\.entityType\} retry/);
assert.match(page, /<dialog ref=\{dialog\} aria-labelledby="retry-title"/);
assert.doesNotMatch(page, /查看检索过程|来源：未返回|<summary|item\.searchDetail/);
const { metadataQuery, manualMetadataSources, canOverwriteMetadata, metadataApplyWarning } = await import('../src/lib/metadata-query.ts');
const all = ['bilibili', 'tencent', 'anilist', 'bangumi', 'mangadex', 'mangaupdates', 'kitsu'];
const enabled = entries => entries.filter(s => s.enabled).map(s => s.id);
const prefs = { configured: false, global: [{ id: 'bangumi', enabled: true }, { id: 'tencent', enabled: false }],
  libraries: { one: [{ id: 'kitsu', enabled: false }, { id: 'bilibili', enabled: true }, { id: 'unknown', enabled: true }], off: [] } };
assert.deepEqual(enabled(manualMetadataSources(false)), all);
assert.deepEqual(enabled(manualMetadataSources(false, prefs, 'other')), all);
assert.deepEqual(enabled(manualMetadataSources(false, prefs, 'one')), ['bilibili']);
assert.deepEqual(enabled(manualMetadataSources(true, prefs, 'one')), ['googlebooks', 'bangumi_novel', 'anilist_novel']);
prefs.configured = true;
assert.deepEqual(enabled(manualMetadataSources(false, prefs, 'off')), []);
assert.deepEqual(enabled(manualMetadataSources(false, prefs, 'other')), ['bangumi']);
assert.deepEqual(enabled(manualMetadataSources(false, prefs, 'one')), ['bilibili']);
assert.deepEqual(manualMetadataSources(false, prefs).map(s => s.id), ['bangumi', 'tencent', 'bilibili', 'anilist', 'mangadex', 'mangaupdates', 'kitsu']);
assert.equal(canOverwriteMetadata(true, 'ai_recognize'), false);
assert.equal(canOverwriteMetadata(false, 'bilibili'), false);
assert.equal(canOverwriteMetadata(true, 'bilibili'), true);
assert.throws(() => metadataApplyWarning(true, { status: 'skipped' }), /没有可更新/);
assert.throws(() => metadataApplyWarning(true, { changed: false }), /没有可更新/);
assert.equal(metadataApplyWarning(true, { status: 'warning' }), '仅部分资料已保存');
assert.match(metadataApplyWarning(true, { syncErrors: 2 }), /2 个阅读单元/);
assert.equal(metadataApplyWarning(true, { status: 'success' }), undefined);
const sources = ['anilist', 'bangumi'];
assert.deepEqual(metadataQuery(' 相反的你我 ', sources, false), {query: '相反的你我', sources, direct: false, error: ''});
for (const address of ['https://ac.qq.com/Comic/comicInfo/id/649765?from=share#abc', 'm.ac.qq.com/comic/index/id/649765', '/Comic/comicInfo/id/649765']) {
  assert.deepEqual(metadataQuery(address, all, false), {query: '649765', sources: ['tencent'], direct: true, error: ''});
  assert.deepEqual(metadataQuery(address, sources, false).sources, ['tencent']);
  assert.deepEqual(metadataQuery(address, [], false).sources, ['tencent']);
  assert.ok(metadataQuery(address, sources, true).error);
}
for (const address of ['https://other.invalid/Comic/comicInfo/id/649765', 'ac.qq.com.evil.invalid/comic/123', 'https://ac.qq.com/Comic/comicInfo/id/649765xx', 'https://ac.qq.com@other.invalid/comic/123']) {
  assert.ok(metadataQuery(address, sources, false).error);
}
assert.equal(metadataQuery('1984', sources, false).direct, false);
for (const url of ['https://manga.bilibili.com/m/detail/mc33598?from=share', 'manga.bilibili.com/detail/mc33598#abc']) {
  assert.deepEqual(metadataQuery(url, [], false), { query: 'https://manga.bilibili.com/detail/mc33598', sources: ['bilibili'], direct: true, error: '' });
  assert.ok(metadataQuery(url, all, true).error);
}
assert.ok(metadataQuery('https://manga.bilibili.com.evil.invalid/detail/mc33598', all, false).error);
assert.match(
  detailPanel,
  /isWork\s*\?\s*`\/api\/works\/\$\{encodeURIComponent\(item\.id\)\}\/translate-metadata`/,
);
assert.match(detailPanel, /data-testid="metadata-edit-translate"/);
assert.match(libraryActions, /targets:\s*selectedItems\.map/);
assert.match(detailPanel, /bindWorkCoverToComic/);
assert.match(
  detailPanel,
  /\/api\/works\/\$\{encodeURIComponent\(item\.id\)\}\/cover/,
);

// Exercise the actual store in memory. The sandbox only has a fake transport.
const modules = {};
let transport;
function load(name, source, tsx = false) {
  const exports = {};
  const code = ts.transpileModule(source, {
    fileName: tsx ? "test.tsx" : "test.ts",
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020, jsx: ts.JsxEmit.ReactJSX },
  }).outputText;
  vm.runInNewContext(code, {
    exports, require: id => modules[id], URLSearchParams, TextDecoder, AbortController, setTimeout, clearTimeout,
    window: { __NOWEN_READER_CONFIG__: { basePath: "/reader" }, addEventListener() {}, removeEventListener() {} }, navigator: { language: "zh-CN" },
    fetch: (...args) => transport(...args),
  }, { filename: name });
  return modules[name] = exports;
}
load("@/lib/base-path", read("lib/base-path.ts"));
let failedSrc;
modules.react = { useState: () => [failedSrc, src => { failedSrc = src; }] };
modules["lucide-react"] = {};
const jsx = (tag, props) => ({ tag, ...props });
modules["react/jsx-runtime"] = { jsx, jsxs: jsx };
const { scraperCoverSrc, ScraperCover } = load("cover", cover, true);
const cloud = { id: "work_1", entityType: "work", hasMetadata: false, representativeComicId: "c115_8" };
const local = { ...cloud, representativeComicId: "file1" };
const cached = "/reader/api/comics/c115_8/thumbnail?cached=1";
const workURL = "/reader/api/opds/work-cover/work_1?v=42";
assert.equal(scraperCoverSrc({ ...cloud, coverUrl: workURL }), cached);
const saved = '/reader/api/works/work_1/cover?v=123';
assert.equal(scraperCoverSrc({ ...cloud, coverUrl: saved }), '/reader/api/works/work_1/cover?cached=1&v=123');
assert.equal(scraperCoverSrc({ ...cloud, coverUrl: saved.replace('work_1', 'other') }), cached);
assert.equal(scraperCoverSrc({ ...cloud, coverUrl: saved.split('?')[0] }), cached);
assert.equal(scraperCoverSrc({ ...local, coverUrl: workURL }), workURL);
assert.equal(scraperCoverSrc({ ...local, coverUrl: workURL.replace("work_1", "work_old") }), "/reader/api/comics/file1/thumbnail?cached=1");
assert.equal(scraperCoverSrc({ ...cloud, coverUrl: "/api/comics/c115_8/thumbnail?v=10" }), `${cached}&v=10`);
assert.equal(scraperCoverSrc({ ...cloud, representativeComicId: "" }), undefined);
assert.equal(scraperCoverSrc({ comicId: "work_old", entityType: "work", entityId: "work_1" }), undefined);
assert.equal(scraperCoverSrc({ comicId: "", coverUrl: "https://example.invalid/p.jpg" }), undefined);
const image = item => ScraperCover({ item }).children.find(child => child?.tag === "img");
const active = { entityType: "work", entityId: "work_1", libraryId: "d115_1", comicId: "c115_8", coverUrl: workURL };
assert.equal(image(active).src, cached);
image(active).onError();
assert.equal(image(active), undefined, "a failed image is removed instead of pointing back to itself");
assert.equal(image(local).src, "/reader/api/comics/file1/thumbnail?cached=1");

// Render only the search panels' own elements. Drive their actual handlers with an in-memory transport.
modules['@/lib/i18n'] = { useTranslation: () => ({}), useLocale: () => ({ locale: 'zh' }) };
modules['@/lib/metadata-query'] = await import('../src/lib/metadata-query.ts');
load('@/api/libraries', read('api/libraries.ts'));
const { loadManualSources } = load('@/hooks/useMetadataSources', read('hooks/useMetadataSources.ts'));
const { MetadataSearch, MetadataSearchBox, MetadataCoverPreview } = load('./MetadataSearch', read('components/MetadataSearch.tsx'), true);
const { WorkMetadataSearch } = load('./WorkMetadataSearch', read('components/WorkMetadataSearch.tsx'), true);
const candidate = { source: 'bilibili', title: '新标题', coverUrl: 'https://example.invalid/test.jpg', genre: '校园', tags: '青春' };
const preview = MetadataCoverPreview({ url: candidate.coverUrl });
assert.equal(preview.referrerPolicy, 'no-referrer');
assert.ok(Object.keys(preview).indexOf('referrerPolicy') < Object.keys(preview).indexOf('src'));
preview.onError();
assert.ok(MetadataCoverPreview({ url: candidate.coverUrl }).children.includes('不可用'));
transport = async () => Response.json({}, { status: 403 });
assert.deepEqual(enabled(await loadManualSources('one', false)), all);

function* elements(element) {
  if (Array.isArray(element)) { for (const child of element) yield* elements(child); }
  else if (element?.tag) { yield element; yield* elements(element.children); }
}
async function panel(Component, props) {
  let index;
  const slots = [];
  const useState = initial => {
    const key = index++;
    const value = arg => typeof arg === 'function' ? arg(slots[key]) : arg;
    if (!(key in slots)) slots[key] = value(initial);
    return [slots[key], next => { slots[key] = value(next); }];
  };
  Object.assign(modules.react, {
    useState, useRef: current => useState({ current })[0],
    useCallback(fn, deps) {
      const key = index++, old = slots[key];
      if (!old || deps.some((dep, i) => dep !== old.deps[i])) slots[key] = { deps, fn };
      return slots[key].fn;
    },
    useEffect(fn, deps) {
      const key = index++, old = slots[key];
      if (old && deps.every((dep, i) => dep === old.deps[i])) return;
      old?.cleanup?.();
      slots[key] = { deps, cleanup: fn() };
    },
  });
  const view = () => { index = 0; return [...elements(Component(props))]; };
  view();
  await new Promise(resolve => setImmediate(resolve));
  view();
  return {
    box: () => view().find(node => node.tag === MetadataSearchBox),
    check: (position, checked) => view().filter(node => node.type === 'checkbox')[position].onChange({ target: { checked } }),
    click(text) {
      const nodes = view();
      const button = nodes.find(node => node.tag === 'button' && [node.title, ...[node.children].flat()].includes(text));
      assert.ok(button, `${text}: ${nodes.find(node => node.role === 'alert')?.children || 'button not found'}`);
      return button.onClick();
    },
    view,
  };
}
const submissions = [];
let outcome = { status: 'success' };
transport = async (url, options) => {
  if (url.endsWith('/sources')) return Response.json(prefs);
  if (url.endsWith('/ai-recognize')) return Response.json({ recognized: { title: 'AI 识别', tags: '科幻' } });
  if (url.endsWith('/apply-metadata') || url.endsWith('/metadata/apply')) {
    submissions.push(JSON.parse(options.body));
    return Response.json(outcome);
  }
  if (url.endsWith('/scrape-metadata')) assert.deepEqual(JSON.parse(options.body).sources, ['kitsu', 'bilibili']);
  else assert.equal(new URL(url, 'https://example.invalid').searchParams.get('sources'), 'bilibili');
  return Response.json({ results: [candidate] });
};
const grouped = await panel(WorkMetadataSearch, { workId: 'series1', groupName: '原题', libraryId: 'one', targetKind: 'series' });
grouped.box().onToggle('kitsu');
await grouped.box().onSearch();
grouped.check(0, true);
await grouped.click('应用');
assert.equal(submissions.length, 1);
assert.equal(submissions[0].overwrite, true);
assert.deepEqual(submissions[0].fields.sort(), ['cover', 'genre', 'tags', 'title']);
grouped.click('选择应用字段 (');
grouped.click('标题');
grouped.click('封面');
await grouped.click('已应用');
assert.deepEqual(submissions.at(-1).fields.sort(), ['genre', 'tags']);
assert.equal(submissions.at(-1).skipCover, true);
await grouped.click('AI 智能识别');
await grouped.click('应用到系列');
assert.equal(submissions.at(-1).overwrite, false);
assert.deepEqual(submissions.at(-1).fields, ['tags']);

let success = 0, refresh = 0;
const target = { entityType: 'work', comicId: 'work1', libraryId: 'one', comicTitle: '原题', retry: true,
  onSuccess: () => success++, onApplied: () => refresh++ };
const retry = await panel(MetadataSearch, target);
await retry.box().onSearch();
retry.check(1, true);
retry.check(0, true);
outcome = { status: 'skipped' };
await retry.click('应用');
assert.equal(submissions.at(-1).skipCover, false);
assert.equal(submissions.at(-1).overwrite, true);
assert.equal(refresh, 0);
retry.check(1, true);
outcome = { status: 'warning', message: '封面未更新' };
await retry.click('应用');
assert.equal(submissions.at(-1).skipCover, true);
assert.equal(refresh, 1);
assert.equal(success, 0);
outcome = { status: 'success' };
const only = await panel(MetadataSearch, { ...target, coverOnly: true });
await only.box().onSearch();
assert.ok(!only.view().some(node => node.type === 'checkbox'));
await only.click('用此封面');
assert.deepEqual(submissions.at(-1), { metadata: { source: candidate.source, coverUrl: candidate.coverUrl }, fields: ['cover'] });
assert.equal(success, 1);
let release, signal;
transport = (_, options) => new Promise(resolve => { release = resolve; signal = options.signal; });
const stale = only.box().onSearch();
only.box().onToggle('bilibili');
only.view();
assert.equal(signal.aborted, true);
release(Response.json({ results: [candidate] }));
await stale;
assert.ok(!only.view().some(node => node.tag === MetadataCoverPreview));

const { getState } = load("./scraper-core", read("lib/stores/scraper-core.ts"));
load("./scraper-queries", read("lib/stores/scraper-queries.ts"));
const { startBatch, cancelBatch, startLibraryScrape, loadStats } = load("./scraper-batch-actions", batch);
const { loadLibrary, toggleSelectItem, startBatchSelected } = load("./library-actions", libraryActions);
const stats = { total: 50, withMetadata: 2, missing: 48 };
const listing = { items: [local], total: 1, totalPages: 1 };
let post, reads = [];
transport = async (url, options) => {
  if (options.method === "POST") return post(url, options);
  reads.push(url);
  return Response.json(url.endsWith("/stats") ? stats : listing);
};
const frame = data => `data:${JSON.stringify(data)}\r\n\r\n`;
const progress = (i, status) => ({ ...active, type: "progress", current: i, total: 50, entityId: `work_${i}`, status,
  title: `作品 ${i}`, source: "bangumi", matchTitle: "原书名", message: "未确认唯一匹配，仍缺：简介、题材" });
const complete = { type: "complete", total: 50, skipped: 47, partial: 1, failed: 1, success: 1 };
const events = Array.from({ length: 47 }, (_, i) => progress(i + 1, "skipped"));
events.push(progress(48, "warning"), progress(49, "failed"), progress(50, "success"));
const bytes = new TextEncoder().encode(frame({ type: "start", total: 50 }) + events.map(frame).join("") + frame(events[0]) + frame(complete).trimEnd());
post = () => new Response(new ReadableStream({ start(controller) {
  for (let i = 0; i < bytes.length; i += 61) controller.enqueue(bytes.slice(i, i + 61));
  controller.close();
} }));
await startBatch();
assert.equal(getState().completedItems.length, 50);
assert.equal(getState().completedItems.filter(item => item.status === "skipped").length, 47);
assert.equal(getState().completedItems[0].message, events[0].message);
assert.equal(getState().completedItems[0].source, "bangumi");
assert.equal(getState().completedItems[0].matchTitle, "原书名");
assert.equal(getState().batchDone.partial, 1);
assert.equal(reads.filter(url => url.endsWith("/stats")).length, 1);
assert.equal(reads.filter(url => url.includes("/library?")).length, 1);

await loadLibrary();
toggleSelectItem(local.id);
getState().libraryItems = [{ id: "novel", entityType: "comic" }];
toggleSelectItem("novel");
let payload;
post = (_, options) => { payload = JSON.parse(options.body); return new Response(frame(events[0])); };
await startBatchSelected();
assert.deepEqual(payload.targets, [{ id: local.id, entityType: "work" }, { id: "novel", entityType: "comic" }]);
assert.equal(getState().batchDone, null);
assert.equal(getState().batchIssue.kind, "error");
assert.equal(getState().completedItems[0].entityId, local.id);
assert.equal(getState().selectedIds.size, 2);
assert.equal(reads.filter(url => url.endsWith("/stats")).length, 2);
assert.equal(reads.filter(url => url.includes("/library?")).length, 3);
post = () => Response.json({ error: "无法启动" }, { status: 409 });
await startBatchSelected();
assert.equal(getState().batchIssue.message, "无法启动");
assert.equal(getState().batchIssue.previousItems[0].message, events[0].message);
assert.equal(getState().batchDone, null);
post = () => new Response(new ReadableStream());
const pending = startBatchSelected();
await new Promise(resolve => setImmediate(resolve));
cancelBatch();
await pending;
assert.equal(getState().batchIssue.kind, "stopped");
assert.equal(getState().batchRunning, false);
post = () => new Response(frame(events[0]) + frame({ ...progress(2, "warning"), entityId: "novel", entityType: "comic", comicId: "novel", libraryId: "local" }) +
  frame({ type: "complete", total: 2, success: 0, failed: 0, partial: 1, skipped: 1 }));
await startBatchSelected();
assert.equal(getState().selectedIds.size, 0);
assert.equal(getState().batchIssue, undefined);
assert.equal(getState().completedItems[1].status, "warning");
assert.equal(getState().completedItems[1].libraryId, "local");
post = (_, options) => { payload = options.body; return new Response(frame(complete)); };
await startLibraryScrape("d115_1", "云端");
assert.equal(payload, undefined);
assert.equal(getState().batchDone.skipped, 47);
getState().batchMode = 'ai';
getState().skipCover = true;
await startLibraryScrape('d115_1', '云端', true);
assert.deepEqual(JSON.parse(payload), {lang: 'zh', mode: 'covers'});
await startLibraryScrape('local', '本地', true);
assert.deepEqual(JSON.parse(payload), {lang: 'zh', mode: 'covers'});
getState().batchMode = 'standard';
getState().skipCover = false;

// An older request can still resolve after abort (e.g. JSON decoding in progress).
for (const [loadData, value, field] of [[loadLibrary, listing, "libraryTotal"], [loadStats, stats, "stats"]]) {
  let finish;
  transport = () => new Promise(resolve => { finish = resolve; });
  const old = loadData();
  transport = async () => Response.json(value);
  await loadData();
  const latest = getState()[field];
  finish(Response.json({ ...value, total: 999 }));
  await old;
  assert.equal(getState()[field], latest);
}
transport = async () => { throw new Error("offline"); };
await Promise.all([loadLibrary(), loadStats()]);
assert.ok(getState().libraryError && getState().statsError);
assert.equal(getState().batchDone.skipped, 47);
getState().libraryPage = 3;
transport = async () => Response.json(listing);
await loadLibrary();
assert.equal(getState().libraryPage, 1);
assert.equal(getState().libraryError, undefined);
console.log("Manual source, overwrite, cover, batch SSE, cancellation and refresh checks passed.");
