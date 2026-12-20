// @ts-nocheck
import assert from "node:assert/strict";
import {
  adjacentReaderPage,
  anchorFromContinuousPage,
  anchorFromUnitPage,
  buildContinuousPages,
  continuousIndexForAnchor,
  getContinuousUnitProgress,
  isAtBackwardBoundary,
  isAtForwardBoundary,
  locateContinuousPage,
  shouldAutoAdvanceChapter,
} from "./continuousReading.ts";

const units = [
  { id: "u1", comicId: "c1", title: "第 1 话", startPage: 0, pageCount: 2, sortIndex: 0 },
  { id: "u2", comicId: "c2", title: "第 2 话", startPage: 0, pageCount: 2, sortIndex: 1 },
];

const pages = buildContinuousPages(units, {
  u1: ["c1-1", "c1-2"],
  u2: ["c2-1", "c2-2"],
});

assert.deepEqual(
  pages.map((page) => [page.url, page.unitId, page.relativePage]),
  [
    ["c1-1", "u1", 0],
    ["c1-2", "u1", 1],
    ["c2-1", "u2", 0],
    ["c2-2", "u2", 1],
  ],
);
assert.deepEqual(buildContinuousPages(units, { u2: ["later"] }), []);
assert.equal(buildContinuousPages([...units, { ...units[1], id: "u3" }], { u1: ["first"], u3: ["later"] }).length, 1);
assert.equal(locateContinuousPage(pages, 2)?.unitId, "u2");
assert.equal(locateContinuousPage(pages, 99)?.relativePage, 1);

assert.deepEqual(
  getContinuousUnitProgress(pages, 3),
  { unitId: "u2", page: 1, totalPages: 2 },
);
assert.equal(getContinuousUnitProgress([], 0), null);
const collected = buildContinuousPages([
  { id: "a", comicId: "archive", startPage: 4, title: "上" },
  { id: "b", comicId: "archive", startPage: 6, title: "下" },
  { id: "c", comicId: "other", startPage: 1, title: "续" },
], { a: ["4", "5"], b: ["6", "7", "8"], c: ["other-1"] });
assert.deepEqual(anchorFromContinuousPage(collected, 3), { unitId: "b", comicId: "archive", relativePage: 1, absolutePage: 7 });
assert.deepEqual(getContinuousUnitProgress(collected, 3), { unitId: "b", page: 1, totalPages: 3 });
assert.deepEqual(anchorFromContinuousPage(collected, 5), { unitId: "c", comicId: "other", relativePage: 0, absolutePage: 1 });

assert.equal(shouldAutoAdvanceChapter(true, "single"), true);
assert.equal(shouldAutoAdvanceChapter(true, "double"), true);
assert.equal(shouldAutoAdvanceChapter(true, "webtoon"), true);
assert.equal(shouldAutoAdvanceChapter(false, "single"), false);

assert.equal(adjacentReaderPage("single", 3, -1, true), 2);
assert.equal(adjacentReaderPage("double", 0, 1, true), 1);
assert.equal(adjacentReaderPage("double", 2, 1, true), 3);
assert.equal(adjacentReaderPage("double", 2, -1, true), 0);
assert.equal(adjacentReaderPage("double", 3, 1, false), 4);
assert.equal(adjacentReaderPage("double", 5, -1, false), 2);
assert.equal(isAtForwardBoundary("single", 1, 2), true);
assert.equal(isAtForwardBoundary("double", 1, 4), false);
assert.equal(isAtForwardBoundary("double", 2, 4), true);
assert.equal(isAtForwardBoundary("double", 0, 4, true), false);
assert.equal(isAtForwardBoundary("double", 3, 4, true), true);
assert.equal(isAtBackwardBoundary("single", 0, 4), true);
assert.equal(isAtBackwardBoundary("double", 1, 4, true), false);
assert.equal(isAtBackwardBoundary("double", 1, 4), true);

const twentiethChapterPages = buildContinuousPages(
  [
    { id: "u19", comicId: "c19", title: "第 19 话", startPage: 0 },
    { id: "u20", comicId: "c20", title: "第 20 话", startPage: 0 },
  ],
  {
    u19: ["19-1", "19-2", "19-3"],
    u20: ["20-1", "20-2", "20-3", "20-4", "20-5", "20-6"],
  },
);

const chapterTwentyPageFive = anchorFromContinuousPage(
  twentiethChapterPages,
  7,
);
assert.deepEqual(
  chapterTwentyPageFive,
  { unitId: "u20", comicId: "c20", relativePage: 4, absolutePage: 4 },
  "closing continuous reading must preserve the actual chapter and relative page",
);
assert.equal(
  continuousIndexForAnchor(twentiethChapterPages, chapterTwentyPageFive),
  7,
  "re-enabling continuous reading must return to the same global page",
);
assert.deepEqual(
  anchorFromUnitPage(
    { id: "u20", comicId: "c20", startPage: 12 },
    4,
  ),
  { unitId: "u20", comicId: "c20", relativePage: 4, absolutePage: 16 },
  "single/double mode must expose a stable Work Unit anchor before switching modes",
);

console.log("continuous reading tests passed");
