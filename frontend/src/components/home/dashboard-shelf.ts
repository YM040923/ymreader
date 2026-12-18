import { useCallback, useMemo, useState } from "react";
import { useComics } from "@/hooks/useComicList";
import type { ApiComic } from "@/hooks/useComicTypes";
import { useWorks } from "@/hooks/useWorks";
import { apiPath } from "@/lib/base-path";
import {
  calculateStoredReadingProgress,
  getReadingPageNumber,
  hasReadingStarted,
  isStoredReadingFinished,
} from "@/lib/progress";
import {
  apiComicToComic,
  mergeNovelAndWorkItems,
  selectWorkReadingTarget,
  workToComic,
} from "@/lib/work-model";
import type { Work } from "@/types/work";
import { chapterTitle } from "@/lib/reader/workFolio";

export function coverSource(src?: string) {
  const path = src?.trim() || "";
  return path.startsWith("/api/") ? apiPath(path) : path;
}

// ContinueReading 的双侧书架：向两边各取至多三本，按阅读顺序回绕。
export function depthPositions(count: number, activeIndex: number) {
  return [-3, -2, -1, 0, 1, 2, 3]
    .filter(offset => Math.abs(offset) < count)
    .map(offset => ({ offset, index: (activeIndex + offset + count) % count }));
}

// 每本只占一个位置；4 为选中位，7 为轮转时的隐藏位。
const slots = [
  [4], [3, 4], [3, 4, 5], [2, 3, 4, 5],
  [1, 2, 3, 4, 5], [1, 2, 3, 4, 5, 6],
  [0, 1, 2, 3, 4, 5, 6], [0, 1, 2, 3, 4, 5, 6, 7],
];

export function shelfPositions(count: number, activeIndex: number) {
  const positions = slots[count - 1];
  if (!positions) return [];
  const offset = positions.indexOf(4) - activeIndex % count + count;
  return positions.map((_, index) => positions[(index + offset) % count]);
}

export function selectContinueReading(works: Work[], novels: ApiComic[]) {
  const readingWorks = works
    .filter(work => work.readingStatus !== "finished" && (
      work.continueUnitId || work.continueComicId || work.lastReadAt || work.readingStatus === "reading"
    ))
    .map(work => {
      // 整部进度和绝对页跳转由 workToComic 处理，页码只显示续读版本所在卷的相对页。
      const comic = workToComic(work);
      const target = selectWorkReadingTarget(work, {});
      const position = target?.isContinue && target.unit.pageCount > 0 ? {
        page: getReadingPageNumber(target.page - target.unit.startPage, target.unit.pageCount),
        count: target.unit.pageCount,
        title: chapterTitle(target.unit),
      } : null;
      return { ...comic, work, position };
    });
  const readingNovels = novels
    .filter(novel => hasReadingStarted(novel.lastReadPage, novel.lastReadAt, novel.readingStatus)
      && !isStoredReadingFinished(novel.lastReadPage, novel.pageCount, novel.lastReadAt, novel.readingStatus))
    .map(novel => ({
      ...apiComicToComic(novel),
      work: null,
      progress: calculateStoredReadingProgress(novel.lastReadPage, novel.pageCount, novel.lastReadAt, novel.readingStatus),
      position: novel.pageCount > 0 ? {
        page: getReadingPageNumber(novel.lastReadPage, novel.pageCount),
        count: novel.pageCount,
        title: novel.title,
      } : null,
    }));
  return mergeNovelAndWorkItems(readingNovels, readingWorks)
    .sort((a, b) => (Date.parse(b.lastReadAt || "") || 0) - (Date.parse(a.lastReadAt || "") || 0))
    .slice(0, slots.length);
}

export function useReadingShelf() {
  const works = useWorks({
    page: 1, pageSize: 8, readingStatus: "reading", sortBy: "lastReadAt", sortOrder: "desc",
  });
  // 小说仍走本地独立目录；限制首屏候选，不遍历书库。
  const novels = useComics({
    page: 1, pageSize: 20, contentType: "novel", sortBy: "lastReadAt", sortOrder: "desc",
  });
  const [selected, select] = useState("");
  const loading = works.loading || novels.loading;
  const comics = useMemo(() => loading ? [] : selectContinueReading(
    works.works, novels.error ? [] : novels.comics,
  ), [loading, works.works, novels.error, novels.comics]);
  const active = Math.max(0, comics.findIndex(comic => comic.id === selected));
  const refetch = useCallback(async () => {
    await Promise.all([works.refetch(), novels.refetch()]);
  }, [works.refetch, novels.refetch]);

  return {
    comics, active, select, loading, error: works.error || novels.error, refetch,
    setWorks: works.setWorks, setNovels: novels.setComics, refreshVisible: works.refreshVisible,
  };
}
