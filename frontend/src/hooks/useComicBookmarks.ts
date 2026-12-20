import { useCallback, useMemo } from "react";
import { useReaderMarks } from "./useReaderSync";

export interface ComicBookmark {
  comicId: string;
  pageIndex: number;
  createdAt: number;
  note?: string;
}

type PageMark = { id: string; pageIndex: number; timestamp: number; note?: string };

export function useComicBookmarks(comicId: string) {
  const { items, setItems, ready, error } = useReaderMarks<PageMark>(comicId, "comic", async () => {
    const raw = localStorage.getItem(`nowen-reader:comic-bookmarks:${comicId}`);
    const legacy: ComicBookmark[] = raw ? JSON.parse(raw) : [];
    if (!Array.isArray(legacy)) return [];
    return legacy.filter(b => b?.comicId === comicId && Number.isInteger(b.pageIndex) && b.pageIndex >= 0)
      .map(({ pageIndex, createdAt, note }) => ({ id: `page:${pageIndex}`, pageIndex, timestamp: createdAt || Date.now(), note }));
  });
  const bookmarks = useMemo(() => items.map(({ pageIndex, timestamp, note }) => ({ comicId, pageIndex, createdAt: timestamp, note }))
    .sort((a, b) => a.pageIndex - b.pageIndex), [items, comicId]);
  const isBookmarked = useCallback((page: number) => items.some(b => b.pageIndex === page), [items]);
  const toggleBookmark = useCallback((pageIndex: number) => {
    setItems(prev => prev.some(b => b.pageIndex === pageIndex)
      ? prev.filter(b => b.pageIndex !== pageIndex)
      : [...prev, { id: `page:${pageIndex}`, pageIndex, timestamp: Date.now() }]);
  }, [setItems]);
  const removeBookmark = useCallback((page: number) => {
    setItems(prev => prev.filter(b => b.pageIndex !== page));
  }, [setItems]);
  return { bookmarks, isBookmarked, toggleBookmark, removeBookmark, ready, error };
}
