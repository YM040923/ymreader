import assert from "node:assert/strict";
import test from "node:test";
import { displayStripImage, drivePageUrls, preloadPlan, ReadingPace, ReaderPreloads } from "../src/lib/reader/imagePreload.ts";

test('compact 115 page list preserves the physical page and base path', () => {
  const urls = drivePageUrls('/prefix/api/comics/c115_book/page/', 60579);
  assert.equal(urls.length, 60579);
  assert.equal(urls[60578], '/prefix/api/comics/c115_book/page/60578');
  for (const n of [-1, 0, 1.5, 100001, NaN]) assert.throws(() => drivePageUrls('', n));
});

test('only the requested 115 page loads before first paint; scrolling can change the target', () => {
  const window = [10, 11, 12, 13];
  assert.deepEqual(window.filter(i => displayStripImage(true, i, 11, false)), [11]);
  assert.deepEqual(window.filter(i => displayStripImage(true, i, 13, false)), [13]);
  assert.deepEqual(window.filter(i => displayStripImage(true, i, 11, true)), window);
  assert.deepEqual(window.filter(i => displayStripImage(false, i, 11, false)), window);
});

const id = "c115_book";
const page = i => `/prefix/api/comics/${id}/page/${i}`;
const pages = Array.from({ length: 12 }, (_, i) => page(i + 40));
const double = { mode: "double" };
const cover = { ...double, coverAlone: true };
function plan(current, options = {}, range = 2, network) {
  return preloadPlan(pages, current, range, id, 40 + current, 52, options, new ReadingPace(), 0, network);
}

test("115: anchor on either leaf, including an offset cover, final and scrolling pages", () => {
  for (const [current, options, visible, ahead] of [
    [0, double, [40, 41], [42, 43]], [1, double, [40, 41], [42, 43]],
    [0, cover, [40], [41, 42]], [2, cover, [41, 42], [43, 44]],
    [10, cover, [49, 50], [51]], [11, cover, [51], []],
    [3, {}, [43], [44, 45]], [6, { mode: "strip" }, [46], [47, 48]],
  ]) {
    const result = plan(current, options);
    assert.deepEqual(result.visible, visible.map(page));
    assert.deepEqual(result.targets.map(t => t.page), ahead);
    assert.equal(result.start, visible.at(-1) + 1);
  }
});

test("respect file boundaries, URL identity, disabled, metered and hard budgets", () => {
  assert.equal(plan(0, double, 0, { saveData: true, rtt: 2000 }).targets.length, 0);
  assert.equal(plan(0, double, 15, { saveData: true }).targets.length, 1);
  assert.equal(plan(0, double, 15, { effectiveType: "3g" }).targets.length, 2);
  assert.equal(plan(0, double, 100).targets.length, 6);
  const limited = (urls, total) => preloadPlan(urls, 0, 5, id, 40, total, {}, new ReadingPace(), 0).targets;
  assert.equal(limited(pages, 42).length, 1);
  assert.equal(limited([page(40), page(41), "/api/comics/c115_other/page/0"], 100).length, 1);
  assert.equal(limited([page(40), page(44)], 100).length, 0);
  const local = preloadPlan(["a", "b", "c", "d", "e", "e"], 2, 4, "local", 12, 16, double, new ReadingPace(), 0);
  assert.equal(local.start, 14);
  assert.deepEqual(local.targets.map(t => t.url), ["e", "b", "a"]);
});

test("measured latency and cadence adjust lead; seeks don't inflate it", () => {
  const pace = new ReadingPace();
  assert.equal(pace.turn(0, 1, 0), 0);
  pace.loaded(80);
  const slow = pace.range(12, 1, true);
  pace.loaded(3000);
  pace.turn(1, 1, 500);
  assert.ok(pace.range(12, 1, true) > slow);
  assert.equal(pace.turn(2, 1, 580), 220);
  assert.equal(pace.turn(2, 1, 620), 180); // appending a chapter must not remove the seek delay
  assert.equal(pace.turn(30, 1, 3200), 220);
  assert.equal(pace.range(0, 1, true), 0);
});

function fakeImages(t) {
  const images = [];
  const original = globalThis.Image;
  globalThis.Image = class {
    complete = false;
    naturalWidth = 0;
    constructor() { images.push(this); }
    removeAttribute(name) { assert.equal(name, "src"); this.aborted = true; }
    loaded() { this.complete = true; this.naturalWidth = 50; return this.onload(); }
  };
  t.after(() => { globalThis.Image = original; });
  return images;
}

const flush = () => new Promise(resolve => setImmediate(resolve));

test("image queue waits for decode, drops failures, and retries only on a later plan", async t => {
  const images = fakeImages(t);
  const q = new ReaderPreloads();
  const { visible, targets } = plan(0, double, 4);
  q.retain(visible, targets);
  q.start(targets);
  assert.deepEqual(images.map(i => i.src), [page(42), page(43)]);
  assert.ok(images.every(i => i.fetchPriority === "low"));
  let decode;
  images[0].decode = () => new Promise(resolve => { decode = resolve; });
  const done = images[0].loaded();
  assert.equal(q.ready(page(42)), undefined);
  images[1].onerror();
  assert.equal(images[2].src, page(44));
  images[2].decode = async () => { throw Error("decode failed"); };
  await images[2].loaded();
  decode();
  await done;
  assert.equal(q.ready(page(42)), images[0]);
  assert.equal(q.ready(page(43)), undefined);
  assert.equal(q.ready(page(44)), undefined);
  assert.equal(images.length, 4);
  q.retain(visible, targets);
  q.start(targets);
  assert.equal(images[4].src, page(43));
  q.retain([], []);
  assert.ok(images[3].aborted && images[4].aborted);
  assert.equal(q.ready(page(42)), undefined);
});

test("canvas takes an in-flight image; seeking drops other speculative transfers", t => {
  const images = fakeImages(t);
  const q = new ReaderPreloads();
  const { visible, targets } = plan(0);
  q.retain(visible, targets);
  q.start(targets);
  assert.equal(q.takeForCanvas(page(41)), images[0]);
  q.retain([page(41)], targets, true);
  assert.ok(!images[0].aborted && images[1].aborted);
});

test('next chapter transfers only decoded originals and releases their URLs once', async t => {
  const images = fakeImages(t);
  const next = new ReaderPreloads();
  const controller = new AbortController();
  const current = new ReaderPreloads(next);
  const url = page(42);
  assert.ok(await next.stage(url, 42, async () => new Response(new Blob(['page42'])), controller.signal));
  assert.equal(current.source(url), url);
  await images[0].loaded();
  assert.match(current.source(url), /^blob:/);
  controller.abort();
  current.retain([url], []);
  next.retain([], []);
  assert.equal(current.ready(url), images[0]);
  assert.equal(next.ready(url), undefined);
  current.retain([], []);
  assert.equal(current.source(url), url);
  await assert.rejects(fetch(images[0].src));
});

test("115 pipeline: one warm request, promote without restarting, abort stale and never bypass denial", async t => {
  const images = fakeImages(t);
  const q = new ReaderPreloads();
  const calls = [];
  const warm = (index, signal) => new Promise(resolve => calls.push({ index, signal, resolve }));
  const move = current => {
    const { visible, targets } = plan(current);
    q.retain(visible, targets);
    q.start(targets, warm);
  };
  move(0);
  assert.deepEqual(calls.map(c => c.index), [41]);
  move(1);
  assert.equal(calls[0].signal.aborted, false);
  calls[0].resolve(true);
  await flush();
  assert.equal(images.length, 0); // now visible; its own GET takes over
  assert.deepEqual(calls.map(c => c.index), [41, 42]);
  let transfer;
  calls[1].resolve({ blob: () => new Promise(resolve => { transfer = resolve; }) });
  await flush();
  assert.equal(calls[2].index, 43);
  assert.equal(images.length, 0);
  transfer(new Blob(['page42']));
  await flush();
  assert.match(images[0].src, /^blob:/);
  assert.equal(q.source(page(42)), images[0].src);
  move(8);
  assert.ok(images[0].aborted && calls[2].signal.aborted);
  calls[2].resolve(true);
  calls[3].resolve(false);
  await flush();
  assert.equal(calls.length, 4);
  assert.equal(images.length, 1);
  move(8);
  q.retain([], []); // hidden/unmounted
  assert.ok(calls[4].signal.aborted);
  calls[4].resolve(true);
  await flush();
  assert.equal(images.length, 1);
});
