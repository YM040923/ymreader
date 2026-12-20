// @ts-nocheck
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { loadLegacyMarks, normalizeNovelBookmarks, normalizeNovelHighlights } from "./novel-bookmarks.ts";
import { novelPreferences, readLegacyNovelPreferences } from "./novel-preferences.ts";
import { bindNovelPosition, initialNovelPosition } from "./novel-position.ts";

function mockGlobal(t, name, value) {
  const previous = Object.getOwnPropertyDescriptor(globalThis, name);
  Object.defineProperty(globalThis, name, { configurable: true, value });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, name, previous);
    else delete globalThis[name];
  });
}

test("旧书签以本地为准，空划线和损坏 JSON 从备份恢复，保留备注", async t => {
  let raw = '[]';
  mockGlobal(t, "localStorage", { getItem: () => raw });
  const backup = async () => [{ chapterIndex: 2, timestamp: 123, text: "段落", note: "想法", positionRatio: 2 }];
  assert.deepEqual(await loadLegacyMarks("bm", normalizeNovelBookmarks, backup), []);
  const [mark] = await loadLegacyMarks("hl", normalizeNovelHighlights, backup, true);
  assert.ok(mark.id);
  assert.equal(mark.note, "想法");
  raw = "{";
  const [bookmark] = await loadLegacyMarks("bm", normalizeNovelBookmarks, backup);
  assert.equal(bookmark.positionRatio, 1);
  assert.equal(bookmark.note, "想法");
  raw = JSON.stringify([{ ...bookmark, id: "stored", name: "回看" }]);
  assert.equal((await loadLegacyMarks("bm", normalizeNovelBookmarks, backup))[0].id, "stored");
  assert.deepEqual(normalizeNovelHighlights([null, {}, { text: "x", chapterIndex: -1 }]), []);
});

test("只迁移实际偏好，不写默认值，Web 模式优先", t => {
  const saved = {};
  mockGlobal(t, "window", { localStorage: { getItem: key => saved[key] ?? null } });
  assert.deepEqual(readLegacyNovelPreferences(), {});
  Object.assign(saved, { novelReaderTheme: "gray", textReaderFontSize: "20", textReaderLineHeight: "1.6",
    textReaderAiTts: "false", textReaderPageMode: "scroll", textReaderTtsRate: "bad" });
  const legacy = readLegacyNovelPreferences();
  assert.deepEqual(legacy, { theme: "gray", fontSize: 20, lineHeight: 1.6, aiTtsEnabled: false, webPageMode: "scroll" });
  assert.equal(novelPreferences({ ...legacy, appPageMode: "swipe" }, "night").pageMode, "scroll");
  assert.equal(novelPreferences({ appPageMode: "swipe" }, "night").pageMode, "swipe");
  assert.equal(novelPreferences({}, "day").theme, "day");
  assert.equal(novelPreferences({ fontSize: 999 }, "day").fontSize, 18);
});

test("第零章可续读；显式章节、无效记录不继承旧比例", () => {
  const detail = { lastReadPage: 0, positionRatio: 0.72 };
  assert.deepEqual(initialNovelPosition(null, 3, detail), { chapterIndex: 0, positionRatio: 0.72 });
  assert.deepEqual(initialNovelPosition("2", 3, detail), { chapterIndex: 2, positionRatio: 0 });
  assert.deepEqual(initialNovelPosition("0", 3, detail), { chapterIndex: 0, positionRatio: 0 });
  assert.deepEqual(initialNovelPosition(null, 3, { ...detail, lastReadPage: 3 }), { chapterIndex: 0, positionRatio: 0 });
});

function fixture(t) {
  const callbacks = [];
  mockGlobal(t, "ResizeObserver", class {
    constructor(callback) { callbacks.push(callback); }
    observe() {}
    disconnect() {}
  });
  const container = Object.assign(new EventTarget(), { scrollTop: 0, scrollHeight: 1100, clientHeight: 0 });
  const inner = { scrollHeight: 1100 };
  const reports = [], pages = [];
  const bind = (mode, current) => bindNovelPosition(container, inner, mode, { current },
    ratio => reports.push(ratio), (...args) => pages.push(args));
  return { container, inner, reports, pages, bind, callbacks };
}

test("布局未就绪不写零；滚动、重排和同章跳转丢弃旧回调", t => {
  const { container, reports, bind, callbacks } = fixture(t);
  const dispose = bind("scroll", 0.6);
  assert.deepEqual(reports, []);
  container.clientHeight = 100;
  callbacks[0]();
  assert.equal(container.scrollTop, 600);
  container.dispatchEvent(new Event("scroll"));
  assert.deepEqual(reports, [0.6]);
  container.scrollTop = 750;
  container.dispatchEvent(new Event("scroll"));
  assert.equal(reports.at(-1), 0.75);
  container.scrollHeight = 2100;
  callbacks[0]();
  assert.equal(container.scrollTop, 1500);
  dispose();
  const close = bind("scroll", 0.1);
  callbacks[0]();
  assert.equal(container.scrollTop, 200);
  assert.equal(reports.at(-1), 0.1);
  close();
});

test("视口二次调整未改变元素尺寸时，不把浏览器的滚动修正当成用户阅读", t => {
  const { container, reports, bind, callbacks } = fixture(t);
  const viewport = new EventTarget();
  container.ownerDocument = { defaultView: viewport };
  container.clientHeight = 794;
  container.scrollHeight = 10330;
  const close = bind("scroll", 0.65);
  container.clientHeight = 796;
  container.scrollHeight = 18810;
  callbacks[0]();
  container.scrollTop = 8249;
  viewport.dispatchEvent(new Event("resize"));
  container.dispatchEvent(new Event("scroll"));
  assert.equal(container.scrollTop, 18014 * 0.65);
  assert.ok(reports.every(value => value === 0.65));
  container.scrollTop = 9007;
  container.dispatchEvent(new Event("scroll"));
  assert.equal(reports.at(-1), 0.5);
  close();
  container.scrollTop = 42;
  viewport.dispatchEvent(new Event("resize"));
  assert.equal(container.scrollTop, 42);
});

test("翻页恢复保留单屏比例，内容变高后再分页，向前跨章落在末页", t => {
  const { container, inner, reports, pages, bind, callbacks } = fixture(t);
  container.clientHeight = 500;
  inner.scrollHeight = 420;
  const dispose = bind("swipe", 0.7);
  assert.deepEqual(pages.at(-1), [500, 1, 0]);
  assert.equal(reports.at(-1), 0.7);
  inner.scrollHeight = 2300;
  callbacks[0]();
  assert.deepEqual(pages.at(-1), [500, 5, 3]);
  dispose();
  bind("swipe", 1)();
  assert.deepEqual(pages.at(-1), [500, 5, 4]);
});

test("小说接线：只读迁移、单次全文搜索和按比例跳转", () => {
  const view = readFileSync(new URL("./TextReaderView.tsx", import.meta.url), "utf8");
  const page = readFileSync(new URL("../../app/novel/[id]/page.tsx", import.meta.url), "utf8");
  assert.doesNotMatch(view + page, /idbSave|localStorage\.setItem\(["'`]/);
  assert.match(view, /useReaderMarks<NovelBookmark>/);
  assert.match(view, /useReaderMarks<TextHighlight>/);
  assert.match(page, /useReaderPreferences\("novel", "global"/);
  const search = view.slice(view.indexOf("const handleSearch ="), view.indexOf("// 更新时间"));
  assert.equal(search.match(/fetch\(/g)?.length, 1);
  assert.match(search, /\/search\?q=\$\{encodeURIComponent\(q\)/);
  assert.doesNotMatch(search, /\/chapter\//);
  assert.match(search, /controller.signal.aborted/);
  assert.match(view, /onPageChange\(result.chapterIndex, result.positionRatio\)/);
  assert.match(view, /onPageChange\(bookmark.chapterIndex, bookmark.positionRatio\)/);
  assert.match(page, /positionRatio: confirmed\?\.positionRatio/);
});
