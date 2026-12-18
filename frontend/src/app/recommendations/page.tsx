"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { ArrowLeft, Sparkles, RefreshCw, Brain, Loader2 } from "lucide-react";
import { useTranslation, useLocale } from "@/lib/i18n";
import { apiClient } from "@/lib/apiClient";
import { useAIStatus } from "@/hooks/useAIStatus";
import { usePrivacyMode } from "@/hooks/usePrivacyMode";
import { PersonalRecommendationCard, usePersonalRecommendations } from "@/components/Recommendations";

export default function RecommendationsPage() {
  const t = useTranslation();
  const { locale } = useLocale();
  const { aiConfigured } = useAIStatus();
  const { enabled, blurNSFW } = usePrivacyMode();
  const searchParams = useSearchParams();
  const contentType = searchParams.get("contentType") || "";
  const libraryIds = searchParams.get("libraryIds") || searchParams.get("libraryId") || "";
  const { recommendations, loading, error, refresh } = usePersonalRecommendations(30, contentType, libraryIds);

  const pending = useRef<AbortController | null>(null);
  const [ai, setAI] = useState<{
    batch: typeof recommendations;
    locale: string;
    loading?: boolean;
    reasons?: Map<string, string>;
    error?: string;
  }>();
  const currentAI = aiConfigured && ai?.batch === recommendations && ai.locale === locale ? ai : undefined;
  useEffect(() => {
    setAI(undefined);
    return () => {
      pending.current?.abort();
      pending.current = null;
    };
  }, [recommendations, locale, aiConfigured]);

  const fetchAiReasons = async () => {
    if (pending.current || !aiConfigured || !recommendations.length) return;
    const controller = new AbortController();
    pending.current = controller;
    const request = { batch: recommendations, locale };
    setAI({ ...request, loading: true });
    const en = locale === "en";
    try {
      // Keep the physical ID through the entire round trip, including when the
      // card opens a manual work or its cover belongs to a different volume.
      const items = recommendations.slice(0, 10).map(({ id, workId, reasons }) => ({ id, workId, reasons }));
      const scope = libraryIds ? `?libraryIds=${encodeURIComponent(libraryIds)}` : "";
      const data = await apiClient.post<{ reasons: Record<string, string> }>(
        `/api/recommendations/ai-reasons${scope}`, { targetLang: locale, items },
        { signal: controller.signal, timeout: 120000 },
      );
      if (controller.signal.aborted) return;
      const reasons = new Map<string, string>();
      for (const { id } of items) {
        const reason = data.reasons?.[id];
        if (typeof reason === "string" && reason.trim()) reasons.set(id, reason.trim());
      }
      if (!reasons.size) throw new Error("No matching recommendation reasons");
      setAI({ ...request, reasons, error: reasons.size < items.length
        ? (en ? "Some AI reasons were unavailable. Try again." : "部分 AI 推荐理由未生成，请重试。")
        : undefined });
    } catch (err) {
      if (controller.signal.aborted) return;
      const status = err && typeof err === "object" && "status" in err ? err.status : undefined;
      let message = en ? "Could not generate AI reasons. Try again." : "AI 推荐理由生成失败，请重试。";
      if (status === 403 || status === 409) {
        message = en ? "Access or recommendations changed. Refresh and try again." : "访问权限或推荐作品已变更，请刷新后重试。";
      } else if (status === 400) {
        message = en ? "Check the cloud AI configuration and try again." : "请检查云端 AI 配置后重试。";
      }
      setAI({ ...request, error: message });
    } finally {
      if (pending.current === controller) pending.current = null;
    }
  };

  return (
    <div className="min-h-screen bg-background">
      <header className="sticky top-0 z-50 border-b border-border/50 bg-background/70 backdrop-blur-xl">
        <div className="mx-auto flex min-h-14 max-w-5xl items-center gap-2 px-3 py-2 sm:min-h-16 sm:gap-4 sm:px-6">
          <Link href="/" aria-label={t.common.back}
            className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border border-border/60 text-muted hover:text-foreground">
            <ArrowLeft className="h-4 w-4" />
          </Link>
          <h1 className="flex min-w-0 flex-1 items-center gap-2 text-lg font-bold text-foreground">
            <Sparkles className="hidden h-5 w-5 shrink-0 text-[color:var(--color-accent)] sm:block" />
            <span className="truncate">{t.recommend.title}</span>
          </h1>
          {aiConfigured && (
            <button type="button" onClick={fetchAiReasons}
              disabled={loading || currentAI?.loading || !recommendations.length}
              aria-label={currentAI?.loading ? t.recommend.aiReasonLoading : t.recommend.aiReasonGenerate}
              title={t.recommend.aiReasonGenerate}
              className="flex min-h-10 items-center gap-1.5 rounded-lg border border-border px-3 text-sm text-[color:var(--color-accent)] hover:bg-card disabled:opacity-50">
              {currentAI?.loading ? <Loader2 className="h-4 w-4 animate-spin" /> : <Brain className="h-4 w-4" />}
              <span className="hidden sm:inline">{t.recommend.aiReasonGenerate}</span>
            </button>
          )}
          <button type="button" onClick={refresh} disabled={loading} aria-label={t.recommend.refresh} title={t.recommend.refresh}
            className="flex min-h-10 items-center gap-1.5 rounded-lg bg-[var(--ym-action)] px-3 text-sm text-[color:var(--ym-on-action)] hover:bg-[var(--ym-action-hover)] disabled:opacity-60">
            <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
            <span className="hidden sm:inline">{t.recommend.refresh}</span>
          </button>
        </div>
      </header>

      <main className="mx-auto max-w-5xl px-3 pb-24 pt-6 sm:px-6 sm:py-8" aria-busy={loading}>
        {currentAI?.error && <p role="alert" className="mb-4 text-sm text-foreground">{currentAI.error}</p>}
        {loading ? (
          <div role="status" className="flex items-center justify-center gap-2 py-32 text-muted">
            <Loader2 className="h-5 w-5 animate-spin text-[color:var(--color-accent)]" />{t.common.loading}
          </div>
        ) : error ? (
          <div role="alert" className="flex flex-col items-center gap-3 py-24 text-foreground">
            <p>{t.recommend.loadFailed}</p>
            <button type="button" onClick={refresh} className="min-h-10 rounded-lg bg-[var(--ym-action)] px-4 text-sm text-[color:var(--ym-on-action)]">
              {t.reader.retry}
            </button>
          </div>
        ) : !recommendations.length ? (
          <p role="status" className="py-32 text-center text-foreground/80">{t.recommend.noRecommendations}</p>
        ) : (
          <div className="grid grid-cols-2 gap-x-3 gap-y-6 sm:grid-cols-3 sm:gap-x-4 md:grid-cols-4 lg:grid-cols-5">
            {recommendations.map(item => (
              <PersonalRecommendationCard key={item.workId || item.id} item={item} blur={enabled && blurNSFW}
                aiReason={currentAI?.reasons?.get(item.id)} />
            ))}
          </div>
        )}
      </main>
    </div>
  );
}
