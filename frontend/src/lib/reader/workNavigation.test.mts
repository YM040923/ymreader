// @ts-nocheck
import assert from "node:assert/strict";
import {
  absolutePageForUnit,
  buildUnitReaderPath,
  clampAbsolutePageToUnit,
  driveOpening,
  openingPage,
  findActiveWorkUnit,
  relativePageForUnit,
  slicePagesForUnit,
} from "./workNavigation.ts";

const work = {
  id: "work_archive",
  pageCount: 10,
  units: [
    {
      id: "unit_1",
      workId: "work_archive",
      comicId: "comic_archive",
      title: "第 1 话",
      displayLabel: "第 1 话",
      startPage: 0,
      pageCount: 4,
      sortIndex: 0,
    },
    {
      id: "unit_2",
      workId: "work_archive",
      comicId: "comic_archive",
      title: "第 2 话",
      displayLabel: "第 2 话",
      startPage: 4,
      pageCount: 6,
      sortIndex: 1,
    },
  ],
};

assert.equal(
  findActiveWorkUnit(work, {
    workId: work.id,
    unitId: "unit_2",
    startPage: 4,
  }, "comic_archive")?.id,
  "unit_2",
);
assert.equal(
  findActiveWorkUnit(work, {
    workId: work.id,
    unitId: "",
    startPage: 7,
  }, "comic_archive")?.id,
  "unit_2",
);

const physicalPages = Array.from({ length: 10 }, (_, index) => `page-${index}`);
assert.deepEqual(
  slicePagesForUnit(physicalPages, work.units[1]),
  ["page-4", "page-5", "page-6", "page-7", "page-8", "page-9"],
);
assert.deepEqual(
  slicePagesForUnit(
    ["page-0", "page-1", "page-2", "page-3"],
    {
      ...work.units[0],
      comicId: "freshly-extracted-pdf",
      startPage: 0,
      pageCount: 0,
    },
  ),
  ["page-0", "page-1", "page-2", "page-3"],
  "a stale zero Work pageCount must not hide pages returned by the comic pages API",
);
assert.equal(clampAbsolutePageToUnit(work.units[1], 2), 4);
assert.equal(clampAbsolutePageToUnit(work.units[1], 99), 9);
assert.equal(relativePageForUnit(work.units[1], 7), 3);
assert.equal(absolutePageForUnit(work.units[1], 3), 7);

assert.equal(
  buildUnitReaderPath(work.id, work.units[1], 7),
  "/reader/comic_archive?page=7&workId=work_archive&unitId=unit_2",
);

const cloud = { ...work.units[1], comicId: 'c115_archive', format: 'CBZ' };
const hint = driveOpening({ ...work, libraryId: 'drive' }, cloud, 7);
const nav = { workId: work.id, unitId: cloud.id, startPage: 7 };
assert.equal(openingPage(hint, nav, cloud.comicId)?.page, 7);
for (const patch of [{ workId: 'other' }, { unitId: 'unit_1' }, { startPage: 8 }]) {
  assert.equal(openingPage(hint, { ...nav, ...patch }, cloud.comicId), undefined);
}
assert.equal(openingPage(hint, nav, 'c115_other'), undefined);
assert.equal(driveOpening(work, cloud, 3), undefined);
assert.equal(driveOpening(work, { ...cloud, pageCount: 0 }, 4), undefined);
assert.equal(driveOpening(work, { ...cloud, format: 'PDF' }, 4), undefined);
assert.equal(driveOpening(work, work.units[1], 7), undefined);
console.log("reader work navigation tests passed");
