import assert from "node:assert/strict";
import test from "node:test";
import { BookFlip, BookTextures, layoutLeaves, spreadPages } from "./realisticFlip.ts";

test("promote in-flight images, retry once on the observed element and discard cancelled textures", () => {
  let redraws = 0;
  const textures = new BookTextures(() => redraws++);
  const requests = [];
  const promotions = [];
  const queue = {
    takeForCanvas(url) {
      promotions.push(url);
      return {
        complete: false, naturalWidth: 0,
        set src(value) { requests.push(value); this.complete = false; },
        removeAttribute(key) { assert.equal(key, "src"); this.removed = true; },
      };
    },
  };
  const image = textures.get("left", queue);
  const other = textures.get("right", queue);
  assert.equal(textures.visibleImage("left"), image);
  assert.equal(image.fetchPriority, "high");
  image.complete = true;
  image.onerror();
  for (let i = 0; i < 20; i++) assert.equal(textures.get("left", queue), image);
  assert.deepEqual(promotions, ["left", "right"]);
  assert.deepEqual(requests, []);
  textures.retry("left");
  textures.retry("left");
  assert.deepEqual(requests, ["left"]);
  assert.equal(textures.visibleImage("left"), image);
  image.complete = true;
  image.naturalWidth = 800;
  image.onload();
  assert.equal(redraws, 3);
  textures.trim(new Set(["left"]));
  assert.equal(other.removed, true);
  assert.equal(other.onload, null);
  assert.equal(textures.visibleImage("right"), undefined);
  assert.equal(textures.visibleImage("left"), image);
  textures.trim();
  assert.equal(textures.visibleImage("left"), undefined);
});

const single = { mode: "single", direction: "ltr", total: 6, coverAlone: false };
const double = { ...single, mode: "double", coverAlone: true };

function start(book, page) {
  const flip = new BookFlip(book);
  flip.sync(page, 0);
  assert.equal(flip.frame(0, false), undefined);
  return flip;
}

function tap(flip, x, now = 0) {
  assert.equal(flip.down(1, x, 250, 1000, 500, now), true);
  return flip.up(1, x, 250, now + 10);
}

test("even/odd counts with either cover rule: every leaf appears exactly once, in physical order", () => {
  for (const direction of ["ltr", "rtl"]) {
    for (const coverAlone of [false, true]) {
      for (let total = 1; total <= 8; total++) {
        const book = { ...double, total, coverAlone, direction };
        const flip = start(book, 0);
        const seen = [];
        for (let page = 0; page < total;) {
          const size = coverAlone && !page ? 1 : Math.min(2, total - page);
          const expected = size === 1 ? [page] : [page, page + 1];
          const physical = direction === "rtl" ? [...expected].reverse() : expected;
          for (const index of expected) assert.deepEqual(spreadPages(book, index), physical);
          seen.push(...expected);
          page += size;
          const action = tap(flip, direction === "rtl" ? 100 : 900);
          if (page === total) assert.equal(action, "next");
          else {
            assert.deepEqual(action, { page });
            flip.sync(action.page, 20);
          }
        }
        assert.deepEqual(seen, Array.from({ length: total }, (_, i) => i));
      }
    }
  }
});

test("resume on second leaf, center tap and same-spread sync never normalize the parent's page", () => {
  const flip = start(double, 2);
  assert.equal(tap(flip, 500), "center");
  assert.equal(flip.animating, false);
  assert.deepEqual(tap(flip, 100), { page: 0 });
  flip.sync(1, 30);
  assert.equal(flip.frame(40, false), undefined);
  assert.deepEqual(tap(flip, 900), { page: 3 });
});

test("RTL and LTR drag from either side or center: direction follows displacement, not touch origin", () => {
  for (const direction of ["ltr", "rtl"]) {
    for (const dx of [-350, 350]) {
      const flip = start({ ...double, direction }, 3);
      const to = (dx < 0) === (direction === "ltr") ? 5 : 1;
      flip.down(7, 500, 350, 1000, 500, 0);
      flip.move(7, 500 + dx, 350);
      const drag = flip.frame(100, false);
      assert.equal(drag.progress, 0.35);
      assert.equal(drag.fromRight, dx < 0);
      assert.equal(drag.to, to);
      assert.deepEqual(flip.up(7, 500 + dx, 350, 400), { page: to });
      flip.sync(to, 400);
      assert.equal(flip.frame(400, false).progress, 0.35);
      assert.ok(flip.frame(450, false).progress > 0.35);
      assert.equal(flip.frame(800, false), undefined);
      assert.equal(flip.up(7, 500 + dx, 350, 810), null);
    }
  }
});

test("short drag rebounds, vertical motion and stale/cancelled pointers cannot commit", () => {
  const flip = start(single, 2);
  flip.down(1, 900, 100, 1000, 500, 0);
  assert.equal(flip.down(2, 0, 0, 1000, 500, 0), false);
  assert.equal(flip.up(2, 300, 100, 50), null);
  assert.equal(flip.up(1, 800, 100, 400), null);
  assert.equal(flip.frame(400, false).progress, 0.1);
  assert.ok(flip.frame(460, false).progress < 0.1);
  assert.equal(flip.frame(700, false), undefined);
  flip.down(1, 900, 100, 1000, 500, 800);
  flip.move(1, 50, 100);
  flip.cancel(1, 850);
  assert.equal(flip.up(1, 50, 100, 900), null);
  assert.equal(flip.frame(1200, false), undefined);
  flip.down(1, 900, 100, 1000, 500, 1300);
  flip.move(1, 900, 400);
  assert.equal(flip.up(1, 900, 100, 1400), null);
  assert.deepEqual(tap(flip, 900, 1600), { page: 3 });
});

test("rapid turns replace animation; adjacent external updates animate without issuing a second action", () => {
  const flip = start(single, 0);
  for (let i = 1; i < 5; i++) {
    assert.deepEqual(tap(flip, 900, i * 20), { page: i });
    flip.sync(i, i * 20 + 10);
    const frame = flip.frame(i * 20 + 15, false);
    assert.equal(frame.from, i - 1);
    assert.equal(frame.to, i);
  }
  flip.down(4, 900, 100, 1000, 500, 100);
  flip.move(4, 400, 100);
  flip.sync(3, 130);
  assert.equal(flip.up(4, 400, 100, 140), null);
  assert.equal(flip.frame(150, false).fromRight, false);
  flip.sync(0, 200);
  assert.equal(flip.frame(210, false), undefined);
  flip.sync(1, 230);
  assert.equal(flip.frame(240, true), undefined);
  assert.deepEqual(tap(flip, 100, 250), { page: 0 });
});

test("chapter boundary is emitted once per edge until leaving the spread, including completed swipes", () => {
  const flip = start({ ...double, total: 5, direction: "rtl" }, 4);
  flip.down(3, 200, 100, 1000, 500, 0);
  flip.move(3, 900, 100);
  flip.cancel(3, 60);
  assert.equal(flip.up(3, 900, 100, 70), null);
  flip.down(3, 200, 100, 1000, 500, 100);
  assert.equal(flip.up(3, 900, 100, 160), "next");
  assert.equal(tap(flip, 100, 200), null);
  assert.equal(tap(flip, 500, 300), "center");
  assert.deepEqual(tap(flip, 900, 400), { page: 1 });
  flip.sync(1, 410);
  flip.sync(3, 500);
  assert.equal(tap(flip, 100, 600), "next");
  flip.sync(0, 650);
  assert.equal(tap(flip, 900, 700), "prev");
  assert.equal(tap(flip, 900, 800), null);
});

test("contain without distortion, center unpaired leaves and join paired images at the spine", () => {
  for (const fit of ["container", "width", "height"]) {
    assert.deepEqual(layoutLeaves([0.5], 1000, 800, fit), [{ x: 300, y: 0, w: 400, h: 800 }]);
    assert.deepEqual(layoutLeaves([2], 1000, 800, fit), [{ x: 0, y: 150, w: 1000, h: 500 }]);
    const [left, right] = layoutLeaves([0.5, 2], 1000, 800, fit);
    assert.equal(left.x + left.w, right.x);
    assert.equal(right.x, 500);
    assert.equal(left.w / left.h, 0.5);
    assert.equal(right.w / right.h, 2);
    assert.ok(left.x >= 0 && left.y >= 0 && right.y >= 0 && right.x + right.w <= 1000);
  }
});
