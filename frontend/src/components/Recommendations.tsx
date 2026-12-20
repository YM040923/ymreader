"use client";

import { useState, useEffect, useRef } from "react";
import { apiClient } from "@/lib/apiClient";
import { useAuth } from "@/lib/auth-context";
import Link from "next/link";
import { Brain, Sparkles, ChevronRight, ChevronUp, ChevronDown, RefreshCw } from "lucide-react";
import { useTranslation } from "@/lib/i18n";
import { fetchAllWorks } from "@/api/works";
import { indexWorksByComicId } from "@/lib/work-model";
import { isNSFW } from "@/lib/nsfw";
import { usePrivacyMode } from "@/hooks/usePrivacyMode";
import NSFWCoverGuard from "@/components/NSFWCoverGuard";
import related from "./similar-comics.module.css";

interface RecommendedComic {
  id: string;
  title: string;
  score: number;
  reasons: string[];
  coverUrl: string;
  author: string;
  genre: string;
  tags: { name: string; color: string }[];
  workId?: string;
  coverAspectRatio?: number;
  type?: string;
  filename?: string;
}

interface PersonalRecommendation extends RecommendedComic {
  // id stays the accessible physical comic ID; only workId opens a work.
  type: "comic" | "novel";
}

const emptyRecommendations: PersonalRecommendation[] = [];

export function usePersonalRecommendations(limit: number, contentType = "", libraryIds = "") {
  const { user } = useAuth();
  const scope = JSON.stringify([user?.id, user?.role, contentType, libraryIds, limit]);
  const [round, setRound] = useState(0);
  const [batch, setBatch] = useState<{
    scope: string;
    round: number;
    recommendations: PersonalRecommendation[];
    error: boolean;
  }>();
  const previous = useRef<{ scope: string; ids: string[] } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const params = new URLSearchParams({
      view: "work", limit: String(limit), excludeRead: "false", shuffle: "true", seed: String(Date.now()),
    });
    if (contentType) params.set("contentType", contentType);
    if (libraryIds) params.set("libraryIds", libraryIds);
    if (previous.current?.scope !== scope) previous.current = null;
    if (previous.current?.ids.length) params.set("previousIds", previous.current.ids.join(","));

    const load = async () => {
      try {
        const { recommendations } = await apiClient.get<{ recommendations: PersonalRecommendation[] }>(
          `/api/recommendations?${params}`, { signal },
        );
        if (signal.aborted) return;
        if (!Array.isArray(recommendations) || recommendations.some(item =>
          !item.id || !Array.isArray(item.reasons) || (item.type !== "novel" && !item.workId)
        )) throw new Error("Invalid work recommendations");
        previous.current = { scope, ids: recommendations.map(item => item.workId || item.id) };
        setBatch({ scope, round, recommendations, error: false });
      } catch {
        if (!signal.aborted) setBatch({ scope, round, recommendations: emptyRecommendations, error: true });
      }
    };
    void load();
    return () => controller.abort();
  }, [scope, round, limit, contentType, libraryIds]);

  // Hide the preceding account/filter/batch synchronously, before effect cleanup.
  const current = batch?.scope === scope && batch.round === round ? batch : undefined;
  return {
    recommendations: current?.recommendations ?? emptyRecommendations,
    loading: !current,
    error: current?.error,
    refresh: () => setRound(n => n + 1),
  };
}

export function PersonalRecommendationCard({ item, aiReason, compact, blur }: {
  item: PersonalRecommendation;
  aiReason?: string;
  compact?: boolean;
  blur: boolean;
}) {
  const { recommend } = useTranslation();
  const labels: Record<string, string> = {
    tag_match: recommend.tagMatch,
    genre_match: recommend.genreMatch,
    same_author: recommend.sameAuthor,
    same_category: recommend.sameCategory,
    highly_rated: recommend.highlyRated,
    unread: recommend.unread,
  };
  const href = item.workId ? `/work/${encodeURIComponent(item.workId)}` : `/novel/${encodeURIComponent(item.id)}`;
  return (
    <article className={`group relative min-w-0 self-start ${compact ? "w-[130px] shrink-0" : ""}`}>
      <div
        className="relative w-full overflow-hidden rounded-xl bg-card has-[button]:z-10"
        style={{ aspectRatio: item.coverAspectRatio && item.coverAspectRatio > 0 ? String(item.coverAspectRatio) : "5 / 7" }}
      >
        <NSFWCoverGuard src={item.coverUrl} alt={item.title} isNSFW={isNSFW(item)} blurEnabled={blur}
          fill unoptimized className="object-contain" sizes={compact ? "130px" : "200px"} />
        {!compact && (
          <span className="absolute right-2 top-2 rounded-full bg-card px-2 py-0.5 text-xs font-semibold text-[color:var(--color-accent)]">
            {Math.round(item.score)}
          </span>
        )}
        <div className="absolute bottom-2 left-2 right-2 flex flex-wrap gap-1">
          {item.reasons.slice(0, compact ? 1 : 2).map(reason => (
            <span key={reason} className="rounded bg-[var(--ym-action)] px-1.5 py-0.5 text-[11px] font-medium text-[color:var(--ym-on-action)]">
              {labels[reason] || reason}
            </span>
          ))}
        </div>
      </div>
      <Link href={href} title={item.title}
        className={`mt-2 line-clamp-2 break-words font-medium text-foreground after:absolute after:inset-0 after:rounded-xl group-hover:text-[color:var(--color-accent)] focus-visible:after:outline-2 ${compact ? "text-xs" : "text-sm"}`}>
        {item.title}
      </Link>
      {!compact && item.author && <p className="mt-0.5 line-clamp-1 text-xs text-muted">{item.author}</p>}
      {aiReason && (
        <p className="mt-1 break-words text-xs leading-snug text-[color:var(--color-accent)]">
          <Brain className="mr-1 inline h-3 w-3" />{aiReason}
        </p>
      )}
    </article>
  );
}

export function RecommendationStrip({ contentType }: { contentType?: string }) {
  const t = useTranslation();
  const { recommendations, loading, error, refresh } = usePersonalRecommendations(8, contentType);
  const { enabled, blurNSFW } = usePrivacyMode();
  const [collapsed, setCollapsed] = useState(false);
  const contentRef = useRef<HTMLDivElement>(null);
  const [contentHeight, setContentHeight] = useState<number | undefined>(undefined);

  // Measure content height for smooth animation
  useEffect(() => {
    if (contentRef.current) {
      const observer = new ResizeObserver((entries) => {
        for (const entry of entries) {
          setContentHeight(entry.contentRect.height);
        }
      });
      observer.observe(contentRef.current);
      return () => observer.disconnect();
    }
  }, [recommendations]);

  return (
    <section className="mb-8 dashboard-glass rounded-2xl p-4 sm:p-5" aria-busy={loading}>
      <div className="mb-4 flex items-center justify-between">
        <button
          type="button"
          aria-expanded={!collapsed}
          onClick={() => setCollapsed(!collapsed)}
          className="flex items-center gap-2 transition-colors hover:opacity-80"
        >
          <Sparkles className="h-5 w-5 text-[color:var(--color-accent)]" />
          <h2 className="text-sm font-semibold text-foreground">
            {t.recommend?.title || "Recommended for You"}
          </h2>
          {collapsed ? (
            <ChevronDown className="h-4 w-4 text-muted" />
          ) : (
            <ChevronUp className="h-4 w-4 text-muted" />
          )}
        </button>
        {!collapsed && (
          <button type="button" onClick={refresh} disabled={loading}
            className="flex min-h-9 items-center gap-1 rounded-lg bg-[var(--ym-action)] px-3 text-xs text-[color:var(--ym-on-action)] disabled:opacity-60">
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
            {error ? t.reader.retry : t.recommend.refresh}
          </button>
        )}
      </div>

      <div
        style={{
          height: collapsed ? 0 : contentHeight ?? "auto",
          overflow: "hidden",
          transition: "height 0.3s ease, opacity 0.3s ease",
          opacity: collapsed ? 0 : 1,
          visibility: collapsed ? "hidden" : "visible",
        }}
      >
        <div ref={contentRef}>
          {!recommendations.length ? (
            <p className="py-4 text-sm text-muted" role={error ? "alert" : "status"}>
              {loading ? t.common.loading : error ? t.recommend.loadFailed : t.recommend.noRecommendations}
            </p>
          ) : (
            <div className="flex gap-3 overflow-x-auto pb-2 scrollbar-hide">
              {recommendations.map(item => (
                <PersonalRecommendationCard key={item.workId || item.id} item={item} compact blur={enabled && blurNSFW} />
              ))}
              <Link
                href={`/recommendations${contentType ? `?contentType=${encodeURIComponent(contentType)}` : ""}`}
                className="flex w-[130px] shrink-0 items-center justify-center rounded-lg border border-border/40 bg-card/30 transition-colors hover:bg-card interactive-scale"
              >
                <div className="flex flex-col items-center gap-1 text-muted">
                  <ChevronRight className="h-5 w-5" />
                  <span className="text-xs">{t.recommend.seeMore}</span>
                </div>
              </Link>
            </div>
          )}
        </div>
      </div>
    </section>
  );
}

/**
 * Similar comics component for comic detail page
 */
export function SimilarComics({ comicId }: { comicId: string }) {
  const t = useTranslation();
  const [similar, setSimilar] = useState<RecommendedComic[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const { enabled, blurNSFW } = usePrivacyMode();
  const section = useRef<HTMLElement>(null);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setLoading(true);
    setError(false);
    setSimilar([]);
    const load = async () => {
      try {
        const data = await apiClient.get<{ similar?: RecommendedComic[] }>(`/api/recommendations/similar/${encodeURIComponent(comicId)}?limit=5`, { signal });
        if (!data.similar?.length || signal.aborted) return;
        const index = indexWorksByComicId(await fetchAllWorks());
        if (signal.aborted) return;
        const seen = new Set([index.get(comicId)?.id]);
        setSimilar(data.similar.flatMap<RecommendedComic>(comic => {
          if (comic.type === 'novel' || /\.(txt|epub|mobi|azw3|html|htm)$/i.test(comic.filename || '')) return [{ ...comic, workId: undefined }];
          const work = index.get(comic.id);
          if (!work || seen.has(work.id)) return [];
          seen.add(work.id);
          return [{ ...comic, id: work.id, workId: work.id, title: work.title, coverUrl: work.coverUrl || comic.coverUrl,
            tags: [...(comic.tags || []), ...(work.tags || []).map(tag => ({ name: tag.name, color: tag.color || '' }))] }];
        }));
      } catch {
        if (!signal.aborted) setError(true);
      } finally {
        if (!signal.aborted) setLoading(false);
      }
    };
    if (!section.current || typeof IntersectionObserver === 'undefined') {
      void load();
      return () => controller.abort();
    }
    const observer = new IntersectionObserver(entries => {
      if (!entries.some(entry => entry.isIntersecting)) return;
      observer.disconnect();
      void load();
    }, { rootMargin: '450px 0px' });
    observer.observe(section.current);
    return () => { observer.disconnect(); controller.abort(); };
  }, [comicId, retry]);

  return (
    <section ref={section} className={related.section} aria-busy={loading}>
      <h2>{t.recommend?.similar || 'Similar Comics'}</h2>
      {loading ? <div className={related.shelf}>
        {Array.from({ length: 5 }, (_, i) => <div key={i} className={`${related.cover} skeleton-shimmer`} />)}
      </div> : error ? <p className={related.message} role="alert">
        {t.recommend?.loadFailed || 'Failed to load'}
        <button type="button" onClick={() => setRetry(n => n + 1)}>{t.reader.retry}</button>
      </p> : !similar.length ? <p className={related.message}>{t.recommend?.noRecommendations || 'No recommendations yet'}</p> : (
        <div className={related.shelf}>
          {similar.map(comic => (
            <article key={comic.id} className={related.card}>
              <div className={related.cover}>
                <NSFWCoverGuard src={comic.coverUrl} alt={comic.title} isNSFW={isNSFW(comic)} blurEnabled={enabled && blurNSFW} fill unoptimized sizes="198px" />
              </div>
              <Link className={related.title} title={comic.title} href={comic.workId ? `/work/${encodeURIComponent(comic.workId)}` : `/novel/${encodeURIComponent(comic.id)}`}>
                {comic.title}
              </Link>
            </article>
          ))}
        </div>
      )}
    </section>
  );
}
