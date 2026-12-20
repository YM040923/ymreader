import { clampPositionRatio } from "./novel-bookmarks.ts";
import type { NovelPosition } from "./text-reader-types";
import type { PageMode } from "./text-reader-themes";

export function initialNovelPosition(
  chapter: string | null,
  total: number,
  detail: { lastReadPage: number; positionRatio?: number } | null,
): NovelPosition {
  const explicit = chapter && /^\d+$/.test(chapter) ? Number(chapter) : -1;
  if (explicit >= 0 && explicit < total) return { chapterIndex: explicit, positionRatio: 0 };
  const saved = detail?.lastReadPage ?? -1;
  if (!Number.isInteger(saved) || saved < 0 || saved >= total) return { chapterIndex: 0, positionRatio: 0 };
  return { chapterIndex: saved, positionRatio: clampPositionRatio(detail?.positionRatio) };
}

// 一次绑定只属于一个已加载的章节和跳转目标。布局变化时，按最近的阅读点重排。
export function bindNovelPosition(
  container: HTMLElement,
  inner: HTMLElement,
  mode: PageMode,
  ratio: { current: number },
  report: (value: number) => void,
  paginate: (height: number, count: number, page: number) => void,
) {
  let maxScroll = -1;
  let lastTop = -1;
  let disposed = false;
  const restore = () => {
    const height = container.clientHeight;
    if (disposed || height <= 0 || !inner.scrollHeight) return;
    if (mode === "swipe") {
      container.scrollTop = 0;
      const count = Math.max(1, Math.ceil(inner.scrollHeight / height));
      paginate(height, count, Math.round(ratio.current * (count - 1)));
    } else {
      maxScroll = Math.max(0, container.scrollHeight - height);
      container.scrollTop = maxScroll * ratio.current;
      lastTop = container.scrollTop;
    }
    // 仅一屏或翻页取整时仍保留原比例，避免跨设备续读点被重置为 0。
    report(ratio.current);
  };
  const recordScroll = () => {
    if (disposed || mode !== "scroll" || maxScroll <= 0 || lastTop === container.scrollTop) return;
    if (maxScroll !== container.scrollHeight - container.clientHeight) return;
    lastTop = container.scrollTop;
    ratio.current = clampPositionRatio(lastTop / maxScroll);
    report(ratio.current);
  };
  restore();
  const observer = new ResizeObserver(restore);
  observer.observe(container);
  observer.observe(inner);
  // 移动视口可能在元素尺寸稳定后再次调整滚动位置，不再触发 ResizeObserver。
  const viewport = container.ownerDocument?.defaultView;
  viewport?.addEventListener("resize", restore);
  container.addEventListener("scroll", recordScroll, { passive: true });
  return () => {
    disposed = true;
    viewport?.removeEventListener("resize", restore);
    observer.disconnect();
    container.removeEventListener("scroll", recordScroll);
  };
}
