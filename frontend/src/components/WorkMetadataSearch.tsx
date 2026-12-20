"use client";

import React, { useState, useCallback, useEffect, useRef } from "react";
import { canOverwriteMetadata, metadataApplyWarning, metadataQuery, metadataSourceNames } from "@/lib/metadata-query";
import { useMetadataSources } from "@/hooks/useMetadataSources";
import { MetadataCoverPreview, MetadataSearchBox } from "./MetadataSearch";
import { useTranslation, useLocale } from "@/lib/i18n";
import { apiPath } from "@/lib/base-path";
import {
  Search,
  Download,
  Check,
  Loader2,
  Sparkles,
  Tag,
  ChevronDown,
  ChevronUp,
} from "lucide-react";

interface MetadataResult {
  title?: string;
  author?: string;
  publisher?: string;
  year?: number;
  description?: string;
  language?: string;
  genre?: string;
  tags?: string;
  coverUrl?: string;
  externalRating?: number;
  externalRatingMax?: number;
  externalRatingSource?: string;
  source: string;
}

// 可选择应用的字段
const APPLICABLE_FIELDS = [
  { id: "title", label: "标题" },
  { id: "author", label: "作者" },
  { id: "description", label: "简介" },
  { id: "genre", label: "类型" },
  { id: "publisher", label: "出版商" },
  { id: "language", label: "语言" },
  { id: "year", label: "年份" },
  { id: "cover", label: "封面" },
  { id: "tags", label: "标签" },
  { id: "rating", label: "外部评分" },
] as const;

function defaultFields(overwrite: boolean) {
  return new Set<string>(APPLICABLE_FIELDS.filter(field => overwrite || field.id !== "title").map(field => field.id));
}

interface Props {
  workId: string;
  libraryId?: string;
  targetKind?: "work" | "series";
  groupName: string;
  contentType?: string;
  allowMemberSync?: boolean;
  onApplied?: (warning?: string) => void;
}

export function WorkMetadataSearch({
  workId,
  libraryId,
  targetKind = "work",
  groupName,
  contentType,
  allowMemberSync = true,
  onApplied,
}: Props) {
  const t = useTranslation();
  const { locale } = useLocale();
  const targetPath = `/api/${targetKind === "series" ? "series" : "works"}/${encodeURIComponent(workId)}`;

  // 根据内容类型选择数据源
  const isNovel = contentType === "novel";
  const { sources, enabledSources, toggleSource } = useMetadataSources(libraryId, isNovel, targetPath);
  const effectiveContentType = isNovel ? "novel" : "comic";
  const getSourceName = (id: string) => metadataSourceNames[id] || (t.metadata?.sources as Record<string, string>)?.[id] || id;

  const [query, setQuery] = useState(groupName);
  const [results, setResults] = useState<MetadataResult[]>([]);
  const [searching, setSearching] = useState(false);
  const [applying, setApplying] = useState<number | null>(null);
  const [applied, setApplied] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [overwrite, setOverwrite] = useState(false);
  const [syncTags, setSyncTags] = useState(allowMemberSync);
  const [syncToVolumes, setSyncToVolumes] = useState(allowMemberSync);

  useEffect(() => {
    setSyncTags(allowMemberSync);
    setSyncToVolumes(allowMemberSync);
  }, [allowMemberSync]);

  const [selectedFields, setSelectedFields] = useState(() => defaultFields(false));
  const [showFieldSelector, setShowFieldSelector] = useState(false);

  // AI 识别
  const [aiLoading, setAiLoading] = useState(false);
  const [aiResult, setAiResult] = useState<{
    recognized?: { title?: string; author?: string; language?: string; genre?: string; year?: number; tags?: string };
    metadata?: { title?: string; author?: string; genre?: string; description?: string; language?: string; year?: number; tags?: string };
  } | null>(null);

  const request = useRef<AbortController | null>(null);
  const input = metadataQuery(query, enabledSources, isNovel);
  const clearSearch = useCallback(() => {
    request.current?.abort();
    setSearching(false);
    setAiLoading(false);
    setAiResult(null);
    setResults([]);
    setApplied(null);
    setError("");
  }, []);

  useEffect(() => {
    setQuery(groupName);
    setOverwrite(false);
    setSelectedFields(defaultFields(false));
  }, [groupName, targetPath, libraryId, isNovel]);
  useEffect(() => {
    clearSearch();
    return () => request.current?.abort();
  }, [clearSearch, groupName, targetPath, libraryId, isNovel, sources, locale]);

  const toggleField = (id: string) => {
    setSelectedFields((prev) => {
      const next = new Set(prev);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  };

  // 在线搜索
  const handleSearch = async (searchTitle = query) => {
    if (!sources || !searchTitle.trim() || searching || applying !== null || aiLoading) return;
    const next = metadataQuery(searchTitle, enabledSources, isNovel);
    clearSearch();
    if (next.error || !next.sources.length) {
      setError(next.error || "请选择数据源");
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setSearching(true);
    try {
      const res = await fetch(apiPath(`${targetPath}/scrape-metadata`), {
        method: "POST",
        signal: controller.signal,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          query: next.query,
          sources: next.sources,
          lang: locale,
          contentType: effectiveContentType,
        }),
      });
      const data = await res.json();
      if (controller.signal.aborted) return;
      if (!res.ok) throw new Error(data.error);
      setResults(data.results || []);
      if (data.notice || !data.results?.length) {
        setError(next.direct ? "未能读取作品，请检查链接或稍后重试" : data.notice || t.metadata?.noResults || "未找到结果");
      }
    } catch (err) {
      if (!controller.signal.aborted) setError(next.direct ? "暂时无法读取作品" : err instanceof Error ? err.message : "搜索失败");
    } finally {
      if (!controller.signal.aborted) setSearching(false);
    }
  };

  const handleApply = async (index: number) => {
    if (applying !== null || selectedFields.size === 0) return;
    const primary = aiResult?.metadata;
    const fallback = aiResult?.recognized;
    const metadata: MetadataResult = index >= 0 ? results[index] : {
      source: "ai_recognize",
      title: primary?.title || fallback?.title,
      author: primary?.author || fallback?.author,
      description: primary?.description,
      language: primary?.language || fallback?.language,
      genre: primary?.genre || fallback?.genre,
      year: primary?.year ?? fallback?.year,
      tags: primary?.tags || fallback?.tags,
    };
    if (!metadata) return;
    setApplying(index);
    setApplied(null);
    setError("");
    try {
      const fields = new Set(Array.from(selectedFields).filter(key => {
        if (key === "tags") return !!(metadata.genre || metadata.tags);
        if (key === "rating") return metadata.externalRating != null;
        if (key === "cover") return !!metadata.coverUrl;
        return !!metadata[key as keyof MetadataResult];
      }));
      const replace = index >= 0 && canOverwriteMetadata(overwrite, metadata.source);
      // 旧系列在补缺模式下另行保护已有封面和评分。锁定与手改由服务端统一判断。
      if (targetKind === "series" && !replace && (fields.has("cover") || fields.has("rating"))) {
        const detail = await fetch(apiPath(targetPath), { cache: "no-store" });
        const { series } = await detail.json();
        if (!detail.ok || !series) throw new Error("读取系列资料失败");
        if (series.coverComicId || series.coverUrl) fields.delete("cover");
        if (series.externalRating != null) fields.delete("rating");
      }
      if (fields.size === 0) throw new Error("没有可应用的字段");
      const res = await fetch(apiPath(`${targetPath}/apply-metadata`), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          metadata, fields: Array.from(fields), overwrite: replace, skipCover: !fields.has("cover"),
          syncTags: allowMemberSync && syncTags && fields.has("tags"),
          syncToVolumes: allowMemberSync && syncToVolumes,
          syncRating: allowMemberSync && syncToVolumes && fields.has("rating"),
        }),
      });
      const warning = metadataApplyWarning(res.ok, await res.json());
      if (!warning) setApplied(index === -1 ? -2 : index);
      onApplied?.(warning);
    } catch (err) {
      setError(err instanceof Error ? err.message : "应用失败");
    } finally {
      setApplying(null);
    }
  };

  // AI 智能识别
  const handleAiRecognize = async () => {
    if (aiLoading || searching || applying !== null) return;
    clearSearch();
    const controller = new AbortController();
    request.current = controller;
    setAiLoading(true);
    try {
      const res = await fetch(apiPath(`${targetPath}/ai-recognize`), {
        method: "POST",
        signal: controller.signal,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ lang: locale }),
      });
      const data = await res.json();
      if (controller.signal.aborted) return;
      if (!res.ok) throw new Error(data.error);
      setAiResult(data);
      setOverwrite(false);
      if (data.recognized?.title) setQuery(data.recognized.title);
    } catch (err) {
      if (!controller.signal.aborted) setError(err instanceof Error ? err.message : "AI 识别失败");
    } finally {
      if (!controller.signal.aborted) setAiLoading(false);
    }
  };

  const handleApplyAiResult = () => {
    if (selectedFields.size === 0 || (!aiResult?.metadata && !aiResult?.recognized)) return;
    return handleApply(-1);
  };

  return (
    <div className="space-y-3">
      <MetadataSearchBox query={query} input={input} isNovel={isNovel} sources={sources} searching={searching}
        disabled={applying !== null || aiLoading} onToggle={toggleSource} onSearch={() => handleSearch()}
        onQuery={value => { clearSearch(); setQuery(value); }}>
        <button type="button"
          onClick={handleAiRecognize}
          disabled={!sources || aiLoading || applying !== null || searching || input.direct || !!input.error}
          className="px-2.5 sm:px-3 py-2 bg-purple-500/20 text-purple-400 rounded-lg text-sm hover:bg-purple-500/30 disabled:opacity-50 flex items-center gap-1.5"
          title="AI 智能识别"
        >
          {aiLoading ? <Loader2 className="w-4 h-4 animate-spin" /> : <Sparkles className="w-4 h-4" />}
          <span className="hidden sm:inline">AI 识别</span>
        </button>
      </MetadataSearchBox>

      {/* 应用选项 */}
      <fieldset disabled={applying !== null} className="flex min-w-0 flex-wrap items-center gap-3">
        {!aiResult && <label className="flex items-center gap-2 text-sm text-foreground cursor-pointer select-none">
          <input
            type="checkbox"
            checked={overwrite}
            disabled={applying !== null || aiLoading}
            onChange={event => {
              const checked = event.target.checked;
              setOverwrite(checked);
              if (checked) setSelectedFields(defaultFields(true));
              else setSelectedFields(previous => {
                const next = new Set(previous);
                next.delete("title");
                return next;
              });
            }}
            className="h-3.5 w-3.5 rounded border-border accent-accent"
          />
          覆盖现有数据（含手改和锁定内容）
        </label>}
        {allowMemberSync && (
          <>
            <label className="flex items-center gap-2 cursor-pointer select-none">
              <input
                type="checkbox"
                checked={syncTags}
                onChange={(e) => setSyncTags(e.target.checked)}
                className="h-3.5 w-3.5 rounded border-border accent-accent"
              />
              <span className="text-xs text-muted">同步标签到所有卷</span>
            </label>
            <label className="flex items-center gap-2 cursor-pointer select-none">
              <input
                type="checkbox"
                checked={syncToVolumes}
                onChange={(e) => setSyncToVolumes(e.target.checked)}
                className="h-3.5 w-3.5 rounded border-border accent-accent"
              />
              <span className="text-xs text-muted">同步元数据到所有卷</span>
            </label>
          </>
        )}
        <button
          onClick={() => setShowFieldSelector(!showFieldSelector)}
          aria-expanded={showFieldSelector}
          className="flex items-center gap-1 text-xs text-accent/80 hover:text-accent"
        >
          <Tag className="w-3 h-3" />
          选择应用字段 ({selectedFields.size}/{APPLICABLE_FIELDS.length})
          {showFieldSelector ? <ChevronUp className="w-3 h-3" /> : <ChevronDown className="w-3 h-3" />}
        </button>
      </fieldset>

      {/* 字段选择器 */}
      {showFieldSelector && (
        <div className="flex flex-wrap gap-1.5 p-2 bg-card border border-border rounded-lg">
          {APPLICABLE_FIELDS.map((field) => (
            <button
              key={field.id}
              aria-pressed={selectedFields.has(field.id)}
              onClick={() => toggleField(field.id)}
              className={`px-2 py-1 rounded text-xs transition-colors ${
                selectedFields.has(field.id)
                  ? field.id === "title"
                    ? "bg-amber-500/20 text-amber-500 ring-1 ring-amber-500/30"
                    : "bg-accent/20 text-accent"
                  : "bg-card-hover text-muted opacity-50"
              }`}
              disabled={applying !== null}
              title={field.id === "title" && overwrite ? "替换现有标题" : undefined}
            >
              {field.label}
            </button>
          ))}
          <button
            disabled={applying !== null}
            onClick={() => {
              if (selectedFields.size === APPLICABLE_FIELDS.length) {
                setSelectedFields(new Set());
              } else {
                setSelectedFields(new Set(APPLICABLE_FIELDS.map((f) => f.id)));
              }
            }}
            className="px-2 py-1 rounded text-xs bg-card-hover text-muted hover:text-foreground"
          >
            {selectedFields.size === APPLICABLE_FIELDS.length ? "取消全选" : "全选"}
          </button>
        </div>
      )}

      {selectedFields.size === 0 && <p role="status" className="text-xs text-muted">请至少选择一个应用字段</p>}
      {error && <div role="alert" className="text-sm text-red-500">{error}</div>}

      {/* AI 识别结果 */}
      {aiResult && (
        <div className="p-3 bg-purple-500/5 border border-purple-500/20 rounded-lg">
          <div className="flex items-center gap-2 mb-2">
            <Sparkles className="w-4 h-4 text-purple-400" />
            <span className="text-sm font-medium text-purple-400">AI 识别结果</span>
          </div>
          <div className="space-y-1 text-xs">
            {(aiResult.metadata?.title || aiResult.recognized?.title) && (
              <div><span className="text-muted">标题：</span><span className="text-foreground">{aiResult.metadata?.title || aiResult.recognized?.title}</span></div>
            )}
            {(aiResult.metadata?.author || aiResult.recognized?.author) && (
              <div><span className="text-muted">作者：</span><span className="text-foreground">{aiResult.metadata?.author || aiResult.recognized?.author}</span></div>
            )}
            {aiResult.metadata?.description && (
              <div><span className="text-muted">简介：</span><span className="text-foreground line-clamp-2">{aiResult.metadata.description}</span></div>
            )}
            {(aiResult.metadata?.genre || aiResult.recognized?.genre) && (
              <div className="flex flex-wrap gap-1 mt-1">
                <span className="text-muted">类型：</span>
                {(aiResult.metadata?.genre || aiResult.recognized?.genre || "").split(",").map((g) => (
                  <span key={g} className="px-1.5 py-0.5 bg-purple-500/10 rounded text-purple-400">{g.trim()}</span>
                ))}
              </div>
            )}
            {(aiResult.metadata?.tags || aiResult.recognized?.tags) && (
              <div className="flex flex-wrap gap-1 mt-1">
                <span className="text-muted">标签：</span>
                {(aiResult.metadata?.tags || aiResult.recognized?.tags || "").split(",").slice(0, 8).map((tag) => (
                  <span key={tag} className="px-1.5 py-0.5 bg-accent/10 rounded text-accent">{tag.trim()}</span>
                ))}
              </div>
            )}
          </div>
          <div className="mt-3 flex gap-2">
            <button
              onClick={handleApplyAiResult}
              disabled={applying !== null || selectedFields.size === 0}
              className={`px-3 py-1.5 rounded text-xs flex items-center gap-1 ${
                applied === -2
                  ? "bg-green-500/20 text-green-400"
                  : "bg-purple-500/20 text-purple-400 hover:bg-purple-500/30"
              } disabled:opacity-50`}
            >
              {applying === -1 ? (
                <Loader2 className="w-3 h-3 animate-spin" />
              ) : applied === -2 ? (
                <Check className="w-3 h-3" />
              ) : (
                <Download className="w-3 h-3" />
              )}
              {applied === -2 ? "已应用" : "应用到系列"}
            </button>
            {aiResult.recognized?.title && (
              <button
                onClick={() => {
                  setQuery(aiResult.recognized!.title!);
                  handleSearch(aiResult.recognized!.title!);
                }}
                className="px-3 py-1.5 rounded text-xs bg-card-hover text-foreground/70 hover:bg-surface flex items-center gap-1"
              >
                <Search className="w-3 h-3" />
                用此标题搜索
              </button>
            )}
          </div>
        </div>
      )}

      {/* 搜索结果列表 */}
      {results.length > 0 && (
        <div className="space-y-2 max-h-80 overflow-y-auto">
          {results.map((result, i) => (
            <div key={i} className="p-3 bg-card border border-border rounded-lg">
              <div className="flex items-start justify-between gap-2">
                {result.coverUrl && <MetadataCoverPreview url={result.coverUrl} title={result.title} />}
                <div className="flex-1 min-w-0">
                  <h4 className="text-sm font-semibold text-foreground [overflow-wrap:anywhere]">{result.title || "未知书名"}</h4>
                  <p className="mt-1 text-[13px] leading-5 text-foreground/80 [overflow-wrap:anywhere]">
                    {[result.author, result.year, result.publisher, result.language, !input.direct && getSourceName(result.source),
                      result.externalRating != null && `评分 ${result.externalRating}${result.externalRatingMax ? `/${result.externalRatingMax}` : ""}`].filter(Boolean).join(" · ")}
                  </p>
                  {result.description && <p className="mt-1 line-clamp-2 text-[13px] leading-5 text-muted [overflow-wrap:anywhere]">{result.description}</p>}
                  {result.genre && (
                    <div className="flex flex-wrap gap-1 mt-1">
                      {result.genre.split(",").slice(0, 5).map((g) => (
                        <span key={g} className="text-xs px-1.5 py-0.5 bg-card-hover rounded text-muted">
                          {g.trim()}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
                <button
                  onClick={() => handleApply(i)}
                  disabled={applying !== null || selectedFields.size === 0}
                  className={`min-h-9 flex-shrink-0 px-2.5 py-1.5 rounded-lg text-sm flex items-center gap-1 ${
                    applied === i
                      ? "bg-green-500/20 text-green-400"
                      : "bg-[var(--ym-action)] text-[color:var(--ym-on-action)] hover:opacity-90"
                  } disabled:opacity-50`}
                >
                  {applying === i ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : applied === i ? (
                    <Check className="w-3 h-3" />
                  ) : (
                    <Download className="w-3 h-3" />
                  )}
                  {applied === i
                    ? (t.metadata?.applied || "已应用")
                    : (t.metadata?.apply || "应用")}
                </button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
