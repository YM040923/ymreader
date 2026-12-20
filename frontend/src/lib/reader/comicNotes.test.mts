// @ts-nocheck
import assert from "node:assert/strict";
import { comicNotes } from "./comicNotes.ts";

const marks = [
  { comicId: "book", pageIndex: 10, note: "海边\n第二行 <b>" },
  { comicId: "other", pageIndex: 8, note: "别的文件" },
  { comicId: "book", pageIndex: 0 },
];
const units = [
  { comicId: "other", startPage: 0, pageCount: 40, title: "无关" },
  { comicId: "book", startPage: 9, pageCount: 3, title: "第二话" },
  { comicId: "book", startPage: 0, pageCount: 9, title: "第一话" },
];
const { filename, text } = comicNotes("book", "海风/合集", marks, units);
assert.equal(filename, "海风_合集-书签.md");
assert.equal(text, "# 海风/合集 · 书签\n\n- 第 1 页 · 第一话（话内第 1 页）\n- 第 11 页 · 第二话（话内第 2 页）\n  > 海边\n  > 第二行 \\<b\\>\n");
assert.equal(comicNotes("missing", "漫画", marks, units), null);
assert.equal(comicNotes("book", "漫画", [], units), null);
assert.equal(marks[0].pageIndex, 10);
