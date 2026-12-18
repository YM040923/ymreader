// Run with node frontend/scripts/test-work-editions.mjs; all requests stay in memory.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import ts from "typescript";
import * as model from "../src/lib/work-model.ts";
import { buildContinuousPages } from "../src/lib/reader/continuousReading.ts";
import { findActiveWorkUnit } from "../src/lib/reader/workNavigation.ts";

const read = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), "utf8");
const primary = { id: "a", workId: "w", comicId: "A", format: "cbz", pageCount: 12, startPage: 0, lastReadPage: 2, sortIndex: 0 };
const alt = { ...primary, id: "b+", comicId: "B #", format: "PDF", pageCount: 20, lastReadPage: 11, lastReadAt: "2026-01-01" };
const first = { ...primary, id: "c", comicId: "C", internalPath: "1", sortIndex: 1, pageCount: 2, lastReadPage: 0 };
const second = { ...first, id: "d", internalPath: "2", startPage: 2, sortIndex: 2, pageCount: 6, lastReadPage: 4 };
const units = [{ ...primary, editions: [primary, alt] }, first, second];
const work = { id: "w", libraryId: "L", coverComicId: "A", pageCount: 20, units };
assert.deepEqual(model.getUnitEditions(units[0]).map((u) => u.id), ["a", "b+"]);
assert.deepEqual(model.getWorkComicIds(work), ["A", "B #", "C"]);
assert.equal(model.indexWorksByComicId([work]).get("B #"), work);
assert.equal(model.selectWorkReadingTarget(work, {}).unit.id, alt.id);
const resumed = model.workToComic({ ...work, continueComicId: alt.comicId, continueUnitId: alt.id, continuePage: 11 });
assert.equal(resumed.readHref, "/reader/B%20%23?page=11&workId=w&unitId=b%2B");
assert.equal(resumed.progress, Math.round(12 / 28 * 100));
assert.equal(model.unitProgress(primary, work).page, 2);
assert.equal(model.unitProgress(second, work).page, 6);
assert.equal(model.unitProgress({ ...alt, lastReadPage: 88 }).page, 19);
assert.equal(model.unitProgress({ ...alt, lastReadPage: 0 }).started, true);
assert.equal(model.unitProgress(first).started, false);
assert.equal(model.buildEditionReaderPath({ ...alt, type: "novel", id: alt.comicId }), "/novel/B%20%23");
assert.equal(model.buildEditionReaderPath({ ...alt, id: alt.comicId, unitId: alt.id }), resumed.readHref);
const location = { libraryId: "L +", directory: "漫画/a&b#", comicId: "C" };
assert.deepEqual(Object.fromEntries(new URL(model.buildFileLocationPath(location), "https://example.invalid").searchParams),
  { view: "files", libraryId: "L +", dir: "漫画/a&b#", focus: "C" });
const files = model.getWorkFiles(work);
assert.deepEqual(files.map((file) => [file.unit.comicId, file.unitCount, file.whole]), [["A", 1, true], ["B #", 1, true], ["C", 2, false]]);
const both = new Set(["B #", "A"]);
assert.equal(model.editionSelectionError(files, both, "bind"), "");
assert.ok(model.editionSelectionError([{ ...files[0], unit: { ...primary, format: "pdf" } }, files[1]], both, "bind"));
assert.ok(model.editionSelectionError(files, new Set(["A"]), "bind"));
assert.ok(model.editionSelectionError(files, new Set(["A", "C"]), "bind"));
assert.ok(model.editionSelectionError(files, new Set(["foreign"]), "auto"));
assert.equal(model.canManageWorkLibrary({ role: "user" }, "L", [{ id: "other", canManage: true }]), false);

const preferred = { ...work, units: [{ ...alt, editions: [primary, alt] }, first, second] };
const calls = [];
const apiClient = {
  get: async (url) => {
    calls.push(url);
    if (url.endsWith("/editions")) return { editions: [alt] };
    return url.includes("?") ? preferred : work;
  },
  post: async (url, body) => { calls.push([url, JSON.parse(JSON.stringify(body))]); return { success: true }; },
};
apiClient.put = apiClient.post;
const api = {};
const code = ts.transpileModule(read("api/works.ts"), {
  compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS },
}).outputText;
vm.runInNewContext(code, { URLSearchParams, exports: api, require: (path) => path === "@/lib/work-model" ? model : { apiClient } });
await api.fetchWork("w");
await api.fetchWork("w", { comicId: alt.comicId });
const projected = await api.fetchWork("w", { unitId: alt.id, comicId: alt.comicId });
assert.deepEqual(calls.splice(0), ["/api/works/w", "/api/works/w?comicId=B+%23", "/api/works/w?unitId=b%2B"]);
assert.equal(findActiveWorkUnit(projected, model.parseReaderNavigation(resumed.readHref.split("?")[1]), alt.comicId).id, alt.id);
assert.deepEqual(buildContinuousPages(projected.units, { a: ["skip"], "b+": ["pdf"], c: ["c"], d: ["d"] }).map((p) => p.url), ["pdf", "c", "d"]);
await api.fetchWorkComics(work);
assert.deepEqual(calls.splice(0), ["/api/comics/A", "/api/comics/B%20%23", "/api/comics/C"]);
await api.batchWorkOperation("favorite", [work, work]);
await api.reorderWorks([work]);
assert.deepEqual(calls.shift(), ["/api/comics/batch", { action: "favorite", comicIds: ["A", "B #", "C"] }]);
assert.deepEqual(calls.shift()[1].orders.map((order) => order.id), ["A", "B #", "C"]);
await api.fetchComicLocation(alt.comicId);
assert.deepEqual(await api.fetchComicEditions(alt.comicId), [alt]);
assert.deepEqual(calls.splice(0), ["/api/comics/B%20%23/location", "/api/comics/B%20%23/editions"]);
for (const action of ["bind", "split", "auto"]) {
  const ids = action === "bind" ? both : new Set([alt.comicId]);
  await api.updateWorkEditions(work, action, ids);
  assert.deepEqual(calls.shift(), [`/api/comics/B%20%23/editions/${action}`, { comicIds: [...ids] }]);
  await assert.rejects(api.updateWorkEditions(work, action, new Set(["A", "foreign"])));
}
assert.equal(calls.length, 0);
const detail = read("app/work/[id]/page.tsx");
assert.doesNotMatch(detail, /fetchWorkComics/);
assert.match(detail, /splitWork\(work.id, \[\.\.\.selectedUnitIds\]/);
assert.match(detail, /<UnitEditions/);
const dialog = read("components/WorkFilesDialog.tsx");
assert.match(dialog, /matches\.slice\(/);
assert.match(dialog, /location.exists && !location.isFolder && location.canDownload/);
assert.match(dialog, /canManage && location.absolutePath/);
assert.match(dialog, /invalidateWorksCache\(\)/);
const reader = read("app/reader/[id]/page.tsx");
assert.match(reader, /fetchWork\(readerNavigation.workId, \{ unitId: readerNavigation.unitId, comicId \}/);
assert.match(reader, /seriesVolumes = useMemo\(\s*\(\) => \[\.\.\.\(readerWork\?\.units \?\? \[\]\)\]\.sort/);
assert.match(reader, /<RelatedEditions [^>]*beforeOpen=\{finish\}/);
assert.match(read("app/novel/[id]/page.tsx"), /<RelatedEditions [^>]*beforeOpen=\{finishReadingActivity\}/);
console.log("Work edition selection, independent progress, physical files, navigation and API contracts passed.");
