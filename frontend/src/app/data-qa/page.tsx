"use client";

import { useState, useEffect, useCallback, useMemo, useRef } from "react";
import { useRouter } from "next/navigation";
import {
  ArrowLeft,
  RefreshCw,
  Search,
  Filter,
  AlertTriangle,
  CheckCircle2,
  Loader2,
  Shield,
  Wrench,
  Eye,
  ChevronDown,
  ChevronUp,
  X,
} from "lucide-react";
import {
  fetchIssues,
  fetchFixPreview,
  executeFix,
  type DataQASummary,
  type DataQAIssue,
  type DataQAFixPreviewResult,
  type DataQAFixResult,
  type DataQAFixResultItem,
  type DataQASkip,
} from "@/api/dataQa";
import { useLocale, useTranslation } from "@/lib/i18n";

// ============================================================
// Issue type display name map
// ============================================================

function useIssueTypeLabels() {
  const t = useTranslation();
  const en = useLocale().locale === "en";
  const map: Record<string, string | undefined> = {
    DRIVE115_INDEX_PENDING: en ? "115 index pending" : "115 目录待补",
    PAGE_COUNT_ZERO: t.dataQa?.pageCountZero,
    PAGE_COUNT_NEGATIVE: t.dataQa?.pageCountNegative,
    SESSION_ORPHAN: t.dataQa?.sessionOrphan,
    SESSION_ZERO_DURATION: t.dataQa?.sessionZeroDuration,
    TOTAL_TIME_ZERO: t.dataQa?.totalTimeZero,
    UCS_TOTAL_TIME_ZERO: t.dataQa?.ucsTotalTimeZero,
    ORPHAN_TAG: t.dataQa?.orphanTag,
    ORPHAN_CATEGORY: t.dataQa?.orphanCategory,
  };
  return (issueType: string) => map[issueType] ?? issueType;
}

// ============================================================
// Severity helpers
// ============================================================

const severityColor: Record<string, string> = {
  p1: "text-red-500 bg-red-500/10 border-red-500/20",
  p2: "text-amber-500 bg-amber-500/10 border-amber-500/20",
  p3: "text-sky-500 bg-sky-500/10 border-sky-500/20",
};

function SeverityBadge({ level }: { level: string }) {
  return (
    <span
      className={`inline-flex items-center rounded-full border px-2 py-0.5 text-xs font-medium ${severityColor[level] ?? "text-muted bg-muted/10 border-muted/20"}`}
    >
      {level === "info" ? "提示" : level.toUpperCase()}
    </span>
  );
}

// ============================================================
// Summary cards
// ============================================================

function isHint(issue: DataQAIssue) {
  return issue.severity === "info" || issue.issueType === "DRIVE115_INDEX_PENDING";
}

function canPreview(issue: DataQAIssue) {
  return !isHint(issue) && issue.autoFixable === true && !!issue.id?.trim();
}

function SummaryCards({ summary, issues }: { summary: DataQASummary; issues: DataQAIssue[] }) {
  const t = useTranslation();
  const en = useLocale().locale === "en";
  const items = [
    { label: t.dataQa?.totalIssues ?? "Total Issues", value: summary.totalIssues, tone: summary.totalIssues > 0 ? "text-foreground" : "text-emerald-500" },
    { label: t.dataQa?.p1Label ?? "P1", value: summary.p1, tone: summary.p1 > 0 ? "text-red-500" : "text-muted" },
    { label: t.dataQa?.p2Label ?? "P2", value: summary.p2, tone: summary.p2 > 0 ? "text-amber-500" : "text-muted" },
    { label: t.dataQa?.p3Label ?? "P3", value: summary.p3, tone: summary.p3 > 0 ? "text-sky-500" : "text-muted" },
    { label: en ? "Notices" : "提示", value: summary.info ?? issues.filter(isHint).length, tone: "text-muted" },
    { label: t.dataQa?.autoFixable ?? "Auto-fixable", value: summary.autoFixable, tone: "text-foreground" },
  ];

  return (
    <dl className="grid grid-cols-2 gap-3 @[18rem]:grid-cols-3 @2xl:grid-cols-6">
      {items.map((item) => (
        <div key={item.label} className="flex flex-col justify-between">
          <dt className="text-sm text-muted">{item.label}</dt>
          <dd className={`mt-1 text-2xl font-semibold tabular-nums ${item.tone}`}>
            {item.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

// ============================================================
// Main page
// ============================================================

export default function DataQAPage({ embedded = false }: { embedded?: boolean }) {
  const router = useRouter();
  const { dataQa } = useTranslation();
  const en = useLocale().locale === "en";
  const revision = useRef(0);
  const [summary, setSummary] = useState<DataQASummary | null>(null);
  const [issues, setIssues] = useState<DataQAIssue[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Filters
  const [filterType, setFilterType] = useState<string>("");
  const [filterSeverity, setFilterSeverity] = useState<string>("");
  const [filterAutoFixable, setFilterAutoFixable] = useState<string>("");
  const [searchText, setSearchText] = useState("");
  const [showFilters, setShowFilters] = useState(true);

  // Action state
  const [previewResult, setPreviewResult] = useState<DataQAFixPreviewResult | null>(null);
  const [fixResult, setFixResult] = useState<DataQAFixResult | null>(null);
  const issueLabel = useIssueTypeLabels();
  const [actionLoading, setActionLoading] = useState<string | null>(null);
  const [confirmDialog, setConfirmDialog] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const clearPreview = useCallback(() => {
    revision.current++;
    setPreviewResult(null);
    setConfirmDialog(false);
    setActionError(null);
  }, []);

  const load = useCallback(async () => {
    clearPreview();
    const request = revision.current;
    setLoading(true);
    setError(null);
    try {
      const data = await fetchIssues();
      if (request !== revision.current) return;
      if (!data.summary || !Array.isArray(data.issues) || data.summary.totalIssues + (data.summary.info ?? 0) !== data.issues.length) {
        throw new Error("Incomplete scan");
      }
      setSummary(data.summary);
      setIssues(data.issues);
    } catch {
      if (request !== revision.current) return;
      setSummary(null);
      setIssues([]);
      setError(en ? "Could not load scan results. Refresh to retry." : "暂时无法读取巡检结果，请刷新重试。");
    } finally {
      if (request === revision.current) setLoading(false);
    }
  }, [clearPreview, en]);

  useEffect(() => {
    void load();
    return () => { revision.current++; };
  }, [load]);

  // Unique issue types for filter dropdown
  const issueTypes = useMemo(() => {
    const s = new Set(issues.map((i) => i.issueType));
    // 修复后类型可能已消失，保留当前筛选，不能悄悄扩大到全部。
    if (filterType) s.add(filterType);
    return Array.from(s).sort();
  }, [issues, filterType]);

  // Filtered issues
  const query = searchText.trim().toLowerCase();
  const filtered = issues.filter((i) => {
    if (filterType && i.issueType !== filterType) return false;
    if (filterSeverity && (isHint(i) ? "info" : i.severity) !== filterSeverity) return false;
    if (filterAutoFixable === "yes" && !canPreview(i)) return false;
    if (filterAutoFixable === "no" && canPreview(i)) return false;
    return !query || [issueLabel(i.issueType), i.issueType, i.entityType, i.entityId, i.title, i.message]
      .some((value) => value?.toLowerCase().includes(query));
  });

  const candidates = filtered.filter(canPreview);
  const pages = candidates.filter((i) => i.issueType === "PAGE_COUNT_ZERO" || i.issueType === "PAGE_COUNT_NEGATIVE");
  const pending = summary?.byType?.DRIVE115_INDEX_PENDING ?? issues.filter((i) => i.issueType === "DRIVE115_INDEX_PENDING").length;
  const busy = !!actionLoading || loading;
  const plannedIds = previewResult?.plans.map((p) => p.issueId) ?? [];

  const candidateById = new Map(candidates.map(i => [i.id, i]));
  const canExecute = !busy && !error && plannedIds.length > 0 && plannedIds.every(id => candidateById.has(id));

  // 本地重扫也走相同的预览和确认，不调用无筛选的整库接口。
  const handleDryRun = async (selection: DataQAIssue[]) => {
    if (busy || confirmDialog || error || selection.length === 0) return;
    const selected = new Map(selection.map((i) => [i.id, i]));
    clearPreview();
    const request = revision.current;
    setActionLoading("preview");
    setFixResult(null);
    const mismatch = en ? "Preview does not match your selection. Refresh and try again." : "预览范围不一致，请刷新后重试。";
    try {
      const result = await fetchFixPreview({ issueIds: Array.from(selected.keys()), fixAll: false });
      if (request !== revision.current) return;
      const excluded = new Set([...result.skipped, ...(result.errors ?? [])].map((item) => item.issueId));
      if (result.dryRun !== true || result.totalPlanned !== result.plans.length) throw new Error(mismatch);
      for (const plan of result.plans) {
        const issue = selected.get(plan.issueId);
        if (!issue || excluded.has(plan.issueId) || plan.safe !== true ||
            issue.issueType !== plan.issueType || issue.entityType !== plan.entityType || issue.entityId !== plan.entityId) {
          throw new Error(mismatch);
        }
        selected.delete(plan.issueId); // 同一记录不能重复进入执行计划。
      }
      setPreviewResult(result);
    } catch (e) {
      if (request === revision.current) setActionError(e instanceof Error && e.message === mismatch ? mismatch :
        (en ? "Preview failed. Refresh and try again." : "未能预览修复，请刷新后重试。"));
    } finally {
      setActionLoading(null);
    }
  };

  const handleExecuteFix = async () => {
    if (!confirmDialog || !canExecute) return;
    clearPreview();
    const request = revision.current;
    setActionLoading("fix");
    setFixResult(null);
    try {
      const result = await executeFix({ issueIds: plannedIds, fixAll: false, confirm: true });
      if (request !== revision.current) return;
      setFixResult(result);
      await load();
    } catch {
      setActionError(en ? "Could not confirm the result. Refresh and preview again before retrying." : "未能确认执行结果，请先刷新核对，再重新预览。");
    } finally {
      setActionLoading(null);
    }
  };

  const card = embedded ? "ys-card" : "surface-card min-w-0 space-y-4 rounded-xl p-4";
  const secondary = embedded ? "ys-secondary" : "inline-flex min-h-11 items-center justify-center gap-2 rounded-xl border border-border px-3 py-2 text-sm hover:bg-card-hover disabled:opacity-50";
  const primary = embedded ? "ys-primary" : "inline-flex min-h-11 items-center justify-center gap-2 rounded-xl bg-accent px-4 py-2 text-sm font-medium text-white hover:bg-accent/90 disabled:opacity-50";
  const field = "min-h-11 w-full min-w-0 rounded-xl border border-border bg-background px-3 py-2 text-sm text-foreground focus:border-accent";

  return (
    <>
      {confirmDialog && canExecute && (
        <dialog
          ref={(dialog) => { if (dialog && !dialog.open) dialog.showModal(); }}
          onCancel={() => setConfirmDialog(false)}
          aria-label={dataQa?.confirmFix ?? "确认修复"}
          className="m-auto w-full max-w-[min(28rem,90vw)] rounded-2xl border border-border bg-card p-5 text-foreground shadow-xl backdrop:bg-black/40"
        >
          <h3 className="text-lg font-semibold">{dataQa?.confirmFix ?? "确认修复"}</h3>
          <p className="mt-2 text-sm text-muted">
            仅执行本次预览的 {plannedIds.length} 项数据库修复，包括预览所列的关联更新。不会改写原文件。请确认已有备份。
          </p>
          <div className="mt-4 flex flex-wrap justify-end gap-3">
            <button type="button" onClick={() => setConfirmDialog(false)} className={secondary}>
              {dataQa?.cancel ?? "取消"}
            </button>
            <button type="button" onClick={handleExecuteFix} className={primary}>
              {dataQa?.confirmExecute ?? "确认执行"}
            </button>
          </div>
        </dialog>
      )}

      <div className={embedded ? "ys-stack ys-inspection" : "mx-auto max-w-5xl space-y-5 px-4 py-6 sm:px-6 [overflow-wrap:anywhere]"}>
        <section className={`${card} @container`} aria-busy={loading}>
          <div className="flex flex-wrap items-center justify-between gap-3">
            {embedded ? (
              <h2>{en ? "Scan results" : "巡检结果"}</h2>
            ) : (
              <div className="flex items-center gap-3">
                <button type="button" aria-label="返回" onClick={() => router.back()} className="rounded-xl p-3 text-muted hover:bg-card-hover">
                  <ArrowLeft className="h-5 w-5" />
                </button>
                <div>
                  <h1 className="text-xl font-bold text-foreground">{dataQa?.title ?? "数据巡检"}</h1>
                  <p className="text-sm text-muted">{dataQa?.settingsDesc}</p>
                </div>
              </div>
            )}
            <button type="button" onClick={load} disabled={busy || confirmDialog} className={secondary}>
              <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
              {loading ? dataQa?.scanning ?? "扫描中..." : dataQa?.refresh ?? "刷新"}
            </button>
          </div>
          {error && <div role="alert" className="text-sm text-red-500">{error}</div>}
          {summary && <SummaryCards summary={summary} issues={issues} />}
          {pending > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-x-3 text-sm text-muted">
              <span>{en ? `${pending} pending 115 indexes are notices. No cloud files were read.` : `115 目录待补 ${pending} 项，不计异常，不读取网盘。`}</span>
              <button type="button" className="min-h-11 text-accent" onClick={() => router.push("/settings?tab=libraries")}>
                {en ? "Manage libraries" : "到书库管理手动补齐封面和目录"}
              </button>
            </div>
          )}
          {summary && issues.length === 0 && !loading && (
            <div role="status" className="flex items-center gap-2 text-sm text-muted">
              {summary.totalIssues || summary.info || pending ? (
                "巡检明细为空，与汇总不一致，请刷新。"
              ) : (
                <><CheckCircle2 className="h-5 w-5 text-emerald-500" />{dataQa?.noIssues ?? "未发现问题"}</>
              )}
            </div>
          )}
        </section>

        {issues.length > 0 && (
          <section className={`${card} @container`}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <button type="button" aria-expanded={showFilters} className="flex min-h-11 items-center gap-2 font-semibold" onClick={() => setShowFilters((v) => !v)}>
                <Filter className="h-4 w-4" />
                {dataQa?.filters ?? "筛选"}
                {showFilters ? <ChevronUp className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
              </button>
              {(filterType || filterSeverity || filterAutoFixable || searchText) && (
                <button type="button" className="min-h-11 text-sm text-accent" disabled={busy || confirmDialog} onClick={() => {
                  clearPreview();
                  setSearchText("");
                  setFilterType("");
                  setFilterSeverity("");
                  setFilterAutoFixable("");
                }}>清除筛选</button>
              )}
            </div>
            {showFilters && (
              <fieldset disabled={busy || confirmDialog} onChange={clearPreview} className="grid min-w-0 grid-cols-1 gap-3 @sm:grid-cols-2 @2xl:grid-cols-4">
                <div className="relative min-w-0">
                  <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted" />
                  <input
                    type="search"
                    aria-label={dataQa?.searchPlaceholder ?? "搜索问题"}
                    placeholder={dataQa?.searchPlaceholder ?? "搜索问题..."}
                    value={searchText}
                    onChange={(e) => setSearchText(e.target.value)}
                    className={`${field} pl-9 placeholder:text-muted`}
                  />
                </div>
                <select aria-label={dataQa?.issueType ?? "问题类型"} value={filterType} onChange={(e) => setFilterType(e.target.value)} className={field}>
                  <option value="">{dataQa?.issueType ?? "问题类型"}: {dataQa?.all ?? "全部"}</option>
                  {issueTypes.map((type) => (
                    <option key={type} value={type}>{issueLabel(type)}</option>
                  ))}
                </select>
                <select aria-label={dataQa?.severity ?? "严重性"} value={filterSeverity} onChange={(e) => setFilterSeverity(e.target.value)} className={field}>
                  <option value="">{dataQa?.severity ?? "严重性"}: {dataQa?.all ?? "全部"}</option>
                  <option value="p1">P1</option>
                  <option value="p2">P2</option>
                  <option value="p3">P3</option>
                  <option value="info">提示</option>
                </select>
                <select aria-label={dataQa?.autoFixableFilter ?? "可自动修复"} value={filterAutoFixable} onChange={(e) => setFilterAutoFixable(e.target.value)} className={field}>
                  <option value="">{dataQa?.autoFixableFilter ?? "可自动修复"}: {dataQa?.all ?? "全部"}</option>
                  <option value="yes">{dataQa?.onlyAutoFixable ?? "仅可自动修复"}</option>
                  <option value="no">{dataQa?.notAutoFixable ?? "不可自动修复"}</option>
                </select>
              </fieldset>
            )}
            <p role="status" className="text-sm text-muted">
              {filtered.length === 0 ? "没有符合筛选条件的记录。" : `当前筛选 ${filtered.length} 项，可预览 ${candidates.length} 项。`}
              {pages.length > 0 && "页数仅核验本地 CBZ/ZIP，每批最多 100 本。"}
            </p>
            <div className="flex flex-wrap items-center gap-3">
              <button type="button" className={secondary} disabled={busy || confirmDialog || !!error || !candidates.length} onClick={() => handleDryRun(candidates)}>
                {actionLoading === "preview" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Eye className="h-4 w-4" />}
                {dataQa?.dryRunPreview ?? "预览修复"}
              </button>
              <button type="button" className={secondary} disabled={busy || confirmDialog || !!error || !pages.length} onClick={() => handleDryRun(pages)}>
                <RefreshCw className="h-4 w-4" />
                预览本地页数重扫
              </button>
              <button type="button" className={primary} disabled={!canExecute || confirmDialog} onClick={() => setConfirmDialog(true)}>
                {actionLoading === "fix" ? <Loader2 className="h-4 w-4 animate-spin" /> : <Shield className="h-4 w-4" />}
                {dataQa?.executeFix ?? "执行修复"}
              </button>
            </div>
            {actionError && <div role="alert" className="text-sm text-red-500">{actionError}</div>}
          </section>
        )}

        {/* Preview result */}
        {previewResult && (
          <div className={card}>
            <div className="flex items-center justify-between">
              <h3 role="status" className="font-semibold">{dataQa?.previewResult ?? "预览结果"} ({previewResult.totalPlanned})</h3>
              <button type="button" aria-label="关闭预览" onClick={clearPreview} className="rounded-xl p-3 text-muted hover:bg-card-hover">
                <X className="h-4 w-4" />
              </button>
            </div>
            {previewResult.plans.length === 0 ? (
              <p className="text-sm text-muted">本次预览没有可执行的修复。</p>
            ) : (
              <div className="space-y-2">
                {previewResult.plans.map((p) => (
                  <div key={p.issueId} className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-background/50 px-3 py-2 text-sm">
                    <span className="font-medium text-foreground">{issueLabel(p.issueType)}</span>
                    <span className="font-medium">{candidateById.get(p.issueId)?.title || `#${p.entityId}`}</span>
                    <span className="text-muted">{p.message}</span>
                    {p.currentVal && <span className="text-muted">{dataQa?.currentLabel ?? "Current:"} {p.currentVal}</span>}
                    {p.expectedVal && <span className="text-emerald-500">{dataQa?.expectedLabel ?? "Expected:"} {p.expectedVal}</span>}
                    <span className="rounded-full bg-emerald-500/10 px-2 py-0.5 text-xs text-emerald-500">已核验</span>
                  </div>
                ))}
              </div>
            )}
            {previewResult.errors?.map((item) => (
              <div key={item.issueId} className="mt-2 text-xs text-red-500">{item.entityId}：{item.reason}</div>
            ))}
            {previewResult.skipped.length > 0 && (
              <div className="mt-2 text-xs text-muted">
                {dataQa?.skipped ?? "Skipped:"} {previewResult.skipped.map((s) => `${s.issueId} (${s.reason})`).join(", ")}
              </div>
            )}
          </div>
        )}

        {/* Fix result */}
        {fixResult && (
          <div className={card}>
            <div className="flex items-center justify-between">
              <h3 className="font-semibold">{dataQa?.fixResult ?? "修复结果"}</h3>
              <button type="button" aria-label="关闭修复结果" onClick={() => setFixResult(null)} className="rounded-xl p-3 text-muted hover:bg-card-hover">
                <X className="h-4 w-4" />
              </button>
            </div>
            <div role="status" className="flex flex-wrap gap-4 text-sm">
              <span className="text-emerald-500">{fixResult.totalExecuted} {dataQa?.executed ?? "executed"}</span>
              <span className="text-muted">{fixResult.skipped.length} {dataQa?.skipped ?? "skipped"}</span>
              <span className="text-red-500">{fixResult.errors.length} {dataQa?.errors ?? "errors"}</span>
            </div>
            {fixResult.executed.length > 0 && (
              <div className="mt-3 max-h-40 space-y-2 overflow-y-auto">
                {fixResult.executed.map((e: DataQAFixResultItem, i: number) => (
                  <div key={i} className="flex items-start gap-2 rounded-lg border border-emerald-500/20 bg-emerald-500/5 p-2 text-xs">
                    <CheckCircle2 className="mt-0.5 h-3 w-3 flex-shrink-0 text-emerald-500" />
                    <div>
                      <span className="font-medium">{e.action}</span>
                      <span className="ml-2 text-muted">{e.entityId}</span>
                      <span className="ml-2 text-muted">{e.before} → {e.after}</span>
                    </div>
                  </div>
                ))}
              </div>
            )}
            {fixResult.skipped.length > 0 && (
              <div className="mt-3 max-h-40 space-y-2 overflow-y-auto">
                {fixResult.skipped.map((e: DataQASkip, i: number) => (
                  <div key={i} className="flex items-start gap-2 rounded-lg border border-amber-500/20 bg-amber-500/5 p-2 text-xs">
                    <AlertTriangle className="mt-0.5 h-3 w-3 flex-shrink-0 text-amber-500" />
                    <div>
                      <span className="font-medium">{e.issueId}</span>
                      <span className="ml-2 text-muted">{e.reason}</span>
                    </div>
                  </div>
                ))}
              </div>
            )}
            {fixResult.errors.length > 0 && (
              <div className="mt-3 max-h-40 space-y-2 overflow-y-auto">
                {fixResult.errors.map((e: DataQAFixResultItem, i: number) => (
                  <div key={i} className="flex items-start gap-2 rounded-lg border border-red-500/20 bg-red-500/5 p-2 text-xs">
                    <AlertTriangle className="mt-0.5 h-3 w-3 flex-shrink-0 text-red-500" />
                    <div>
                      <span className="font-medium">{e.action}</span>
                      <span className="ml-2 text-muted">{e.entityId}</span>
                      {e.reason && <span className="ml-2 text-muted">{e.reason}</span>}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        {/* Issue list */}
        {filtered.length > 0 && (
          <section className={card} aria-label="巡检明细">
            <ul className={embedded ? undefined : "divide-y divide-border"}>
              {filtered.map((issue) => <IssueRow key={issue.id} issue={issue} />)}
            </ul>
          </section>
        )}
      </div>
    </>
  );
}

// ============================================================
// Issue row
// ============================================================

function IssueRow({ issue }: { issue: DataQAIssue }) {
  const { dataQa } = useTranslation();
  const issueLabel = useIssueTypeLabels();
  const typeLabel = issueLabel(issue.issueType);
  const entity = `${issue.entityType} #${issue.entityId}`;
  const subject = issue.title?.trim() || entity;

  return (
    <li className="space-y-1.5 py-4 text-sm text-foreground first:pt-0 last:pb-0 [overflow-wrap:anywhere]">
      <div className="flex flex-wrap items-center gap-2">
        <SeverityBadge level={isHint(issue) ? "info" : issue.severity} />
        <span className="font-semibold" title={issue.issueType}>{typeLabel}</span>
        {canPreview(issue) && (
          <span className="inline-flex items-center gap-1 font-medium text-accent">
            <Wrench className="h-4 w-4" />{dataQa?.autoFixBadge ?? "auto-fix"}
          </span>
        )}
      </div>
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="font-medium" title={entity}>{subject}</span>
        {issue.message && issue.message !== subject && issue.message !== typeLabel && <span>{issue.message}</span>}
      </div>
      {(issue.currentVal || issue.expectedVal) && (
        <div className="flex flex-wrap gap-x-4 gap-y-1 tabular-nums">
          {issue.currentVal && <span>{dataQa?.currentLabel ?? "Current:"} <strong>{issue.currentVal}</strong></span>}
          {issue.expectedVal && <span>{dataQa?.expectedLabel ?? "Expected:"} <strong>{issue.expectedVal}</strong></span>}
        </div>
      )}
    </li>
  );
}