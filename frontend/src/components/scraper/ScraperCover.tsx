import { useState } from "react";
import { BookOpen } from "lucide-react";
import { apiPath, stripBasePath } from "@/lib/base-path";
import type { LibraryItem, ProgressItem } from "@/lib/scraper-store";

type CoverItem = LibraryItem | ProgressItem;

/** 只接受本站封面路由。进度行的 id 是结果键，绝不能当作作品或文件 ID。 */
export function scraperCoverSrc(item: CoverItem, version?: number): string | undefined {
  const row = !("comicId" in item);
  const workId = item.entityType === "work" ? (row ? item.id : item.entityId) : undefined;
  const representative = row ? (workId ? item.representativeComicId : item.id) : item.comicId;
  const cloud = representative?.startsWith("c115_") || (row ? item.id?.startsWith("c115_") : item.libraryId?.startsWith("d115_"));
  const [path, query] = stripBasePath(item.coverUrl || "").split("?");
  const v = new URLSearchParams(query).get("v");
  const cacheVersion = v && /^\d+$/.test(v) ? v : undefined;
  if (workId && cacheVersion && path === `/api/works/${workId}/cover`) {
    return apiPath(`${path}?cached=1&v=${version || cacheVersion}`);
  }
  // 旧 OPDS 地址只允许已缓存的本地作品。
  if (!cloud && representative && workId && cacheVersion && path === `/api/opds/work-cover/${workId}`) {
    return apiPath(`${path}?v=${version || cacheVersion}`);
  }
  const coverId = path.match(/^\/api\/comics\/([\w.-]+)\/thumbnail$/)?.[1];
  // series_ 是另一条会重定向的路由，不是物理漫画缩略图。
  const physical = (id?: string) => id && /^[\w-][\w.-]*$/.test(id) && !/^(work_|series_|d115_)/.test(id) && id !== workId;
  const useCover = physical(coverId) && (!cloud || coverId?.startsWith("c115_"));
  const id = useCover ? coverId : representative;
  if (!physical(id)) return;
  const revision = version || (useCover ? cacheVersion : undefined);
  return apiPath(`/api/comics/${id}/thumbnail?cached=1${revision ? `&v=${revision}` : ""}`);
}

export function ScraperCover({ item, version }: { item: CoverItem; version?: number }) {
  const src = scraperCoverSrc(item, version);
  const [failed, setFailed] = useState<string>();
  return (
    <span aria-hidden="true" className="absolute inset-0 flex items-center justify-center bg-surface text-muted">
      <span className="absolute inset-y-0 left-[10%] border-l border-border" />
      <BookOpen className="ml-[8%] h-auto w-1/2 max-w-8" />
      {src && src !== failed && (
        <img key={src} src={src} alt="" loading="lazy" decoding="async"
          className="absolute inset-0 h-full w-full object-cover"
          onError={() => setFailed(src)} />
      )}
    </span>
  );
}
