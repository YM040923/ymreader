import { useEffect } from 'react';
import { getBasePath } from '@/lib/base-path';
import { useAuth } from '@/lib/auth-context';
import { appendMark, type ReadMark } from '@/lib/reader/workFolio';

const byWork = new Map<string, ReadMark[]>();
function scope(user: string, work: string) {
  return JSON.stringify([getBasePath(), user, work]);
}

export function recentMarks(user: string | undefined, work: string) {
  return user ? byWork.get(scope(user, work)) || [] : [];
}

export function useReadingRecall(enabled: boolean, workId: string, unitId: string | undefined, comicId: string, page: number, url?: string) {
  const { user } = useAuth();
  const uid = user?.id;
  useEffect(() => {
    if (!enabled || !workId || !unitId || !uid || !url) return;
    const path = new URL(url, document.baseURI).href;
    const timer = window.setTimeout(() => {
      if (document.hidden) return;
      // Reader views also mount preloaded neighbours. Only count the current, painted page.
      const painted = Array.from(document.querySelectorAll<HTMLImageElement>('.reader-shell img')).some(image => {
        if (!image.complete || !image.naturalWidth || image.src !== path) return false;
        const rect = image.getBoundingClientRect();
        return rect.width > 0 && rect.height > 0 && rect.right > 0 && rect.bottom > 0 && rect.top < innerHeight && rect.left < innerWidth;
      });
      if (!painted) return;
      const key = scope(uid, workId);
      const marks = appendMark(byWork.get(key) || [], { unitId, comicId, page });
      byWork.delete(key);
      byWork.set(key, marks);
      if (byWork.size > 20) byWork.delete(byWork.keys().next().value!);
    }, 650);
    return () => window.clearTimeout(timer);
  }, [enabled, uid, workId, unitId, comicId, page, url]);
}
