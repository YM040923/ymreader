"use client";

import { apiPath } from "@/lib/base-path";
import { useState, useEffect, useCallback, useMemo } from "react";
import {
  Activity,
  CheckCircle,
  AlertTriangle,
  XCircle,
  RefreshCw,
  Monitor,
  Copy,
  ExternalLink,
} from "lucide-react";

// ============================================================
// Types
// ============================================================

interface DiagnosticItem {
  id: string;
  name: string;
  status: "ok" | "warning" | "error";
  message: string;
  detail?: string;
  hint?: string;
}

interface DiagnosticReport {
  generatedAt: string;
  os: string;
  arch: string;
  items: DiagnosticItem[];
  summary: {
    total: number;
    ok: number;
    warnings: number;
    errors: number;
  };
}

type DiagnosticCategory = "filesystem" | "cloud" | "tools" | "database" | "runtime" | "storage";

interface CategoryDef {
  key: DiagnosticCategory;
  label: string;
  prefixes: string[];
}

// ============================================================
// Constants
// ============================================================

const CATEGORIES: CategoryDef[] = [
  {
    key: "filesystem",
    label: "文件系统",
    prefixes: ["scan-dir", "scan-dirs", "data-dir", "cache-dir"],
  },
  {
    key: "cloud",
    label: "115 网盘",
    prefixes: ["cloud-library-"],
  },
  {
    key: "tools",
    label: "渲染与工具",
    prefixes: ["pdf", "thumbnail", "vips", "convert", "ffmpeg"],
  },
  {
    key: "database",
    label: "数据库",
    prefixes: ["database", "comic-count"],
  },
  {
    key: "runtime",
    label: "运行环境",
    prefixes: ["docker", "environment", "go-version"],
  },
  {
    key: "storage",
    label: "存储空间",
    prefixes: ["disk", "cache-size"],
  },
];

const STATUS_ORDER = { error: 0, warning: 1, ok: 2 };

// ============================================================
// Helpers
// ============================================================

function diagnosticHint(item: DiagnosticItem) {
  return item.id === 'pdf-renderer' ? item.hint?.replace('，或在站点设置中配置 PdfRendererPath', '') : item.hint;
}

function classifyItem(item: DiagnosticItem): DiagnosticCategory {
  const id = item.id.toLowerCase();
  for (const cat of CATEGORIES) {
    for (const prefix of cat.prefixes) {
      if (id.startsWith(prefix) || id.includes(prefix)) return cat.key;
    }
  }
  return "runtime";
}

function healthScore(summary: { total: number; ok: number; warnings: number; errors: number }): number {
  if (summary.total === 0) return 100;
  // Errors cost more than warnings
  const deductions = summary.errors * 15 + summary.warnings * 5;
  return Math.max(0, Math.round(((summary.total * 10 - deductions) / (summary.total * 10)) * 100));
}

function healthLabel(score: number): string {
  if (score >= 95) return "优秀";
  if (score >= 80) return "良好";
  if (score >= 60) return "注意";
  return "需要处理";
}

function healthColor(score: number): string {
  if (score >= 95) return "text-emerald-500";
  if (score >= 80) return "text-emerald-400";
  if (score >= 60) return "text-amber-500";
  return "text-red-500";
}

function statusBg(status: string): string {
  switch (status) {
    case "warning":
      return "border-amber-500/30 bg-amber-500/5 dark:border-amber-500/20";
    case "error":
      return "border-red-500/30 bg-red-500/5 dark:border-red-500/20";
    default:
      return "";
  }
}

function StatusIcon({ status, size = "h-4 w-4" }: { status: string; size?: string }) {
  switch (status) {
    case "ok":
      return <CheckCircle className={`${size} text-emerald-500`} />;
    case "warning":
      return <AlertTriangle className={`${size} text-amber-500`} />;
    case "error":
      return <XCircle className={`${size} text-red-500`} />;
    default:
      return <Activity className={`${size} text-muted`} />;
  }
}

// ============================================================
// Main component
// ============================================================

type DiagnosticLink = (tab: 'libraries' | 'logs' | 'data-qa' | 'data-admin', section?: string) => void;

export default function NASDiagnosticsPanel({ onOpenTab }: { onOpenTab: DiagnosticLink }) {
  const [report, setReport] = useState<DiagnosticReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [category, setCategory] = useState<DiagnosticCategory | "">("");
  const [copyFeedback, setCopyFeedback] = useState(false);

  const loadReport = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await fetch(apiPath("/api/system/diagnostics"), { credentials: "include" });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      setReport(data);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载失败");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadReport();
  }, [loadReport]);

  // Categorize items
  const categorized = useMemo(() => {
    if (!report) return new Map<DiagnosticCategory, DiagnosticItem[]>();
    const map = new Map<DiagnosticCategory, DiagnosticItem[]>();
    for (const item of report.items) {
      const cat = classifyItem(item);
      if (!map.has(cat)) map.set(cat, []);
      map.get(cat)!.push(item);
    }
    return map;
  }, [report]);

  const handleCopy = async () => {
    if (!report) return;
    const lines: string[] = [
      `系统诊断报告`,
      `检测时间: ${new Date(report.generatedAt).toLocaleString("zh-CN")}`,
      `平台: ${report.os}/${report.arch}`,
      `总计: ${report.summary.total}  通过: ${report.summary.ok}  警告: ${report.summary.warnings}  错误: ${report.summary.errors}`,
      ``,
    ];
    for (const item of report.items) {
      const icon = item.status === "ok" ? "✓" : item.status === "warning" ? "⚠" : "✗";
      lines.push(`${icon} [${item.name}] ${item.message}`);
      if (item.detail) lines.push(`  路径: ${item.detail}`);
      if (item.hint) lines.push(`  建议: ${diagnosticHint(item)}`);
    }
    try {
      await navigator.clipboard.writeText(lines.join("\n"));
      setCopyFeedback(true);
      setTimeout(() => setCopyFeedback(false), 2000);
    } catch {
      // fallback
    }
  };

  const score = report ? healthScore(report.summary) : 0;

  // ============================================================
  // Loading state
  // ============================================================
  if (loading) {
    return (
      <div className="space-y-4 animate-pulse">
        <div className="h-40 rounded-2xl bg-muted" />
        <div className="h-24 rounded-2xl bg-muted" />
        <div className="h-16 rounded-2xl bg-muted" />
        <div className="h-16 rounded-2xl bg-muted" />
      </div>
    );
  }

  // ============================================================
  // Error state
  // ============================================================
  if (error) {
    return (
      <div className="rounded-2xl border border-red-500/20 bg-red-500/5 p-8 text-center">
        <XCircle className="mx-auto h-10 w-10 text-red-400" />
        <h3 className="mt-3 text-sm font-semibold text-foreground">诊断加载失败</h3>
        <p className="mt-1 text-xs text-muted">{error}</p>
        <button
          onClick={loadReport}
          className="mt-4 inline-flex items-center gap-2 rounded-xl bg-red-500/10 px-4 py-2 text-sm text-red-500 hover:bg-red-500/20 transition-colors"
        >
          <RefreshCw className="h-4 w-4" />
          重试
        </button>
      </div>
    );
  }

  if (!report) return null;

  const issueCount = report.summary.warnings + report.summary.errors;
  const categoryItems = category ? categorized.get(category) : undefined;
  const visibleItems = [...(categoryItems ?? report.items)].sort((a, b) => STATUS_ORDER[a.status] - STATUS_ORDER[b.status]);

  return (
    <div className="space-y-5">
      {/* ── Layer 1: Health Overview ── */}
      <div className="rounded-2xl border border-border/40 bg-card/70 backdrop-blur-xl p-5 sm:p-6 shadow-sm">
        <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
          {/* Left: score + status */}
          <div className="flex items-center gap-4">
            <div className="flex h-20 w-20 flex-shrink-0 flex-col items-center justify-center rounded-2xl bg-gradient-to-br from-accent/10 to-accent/5">
              <span className={`text-3xl font-bold tracking-tight ${healthColor(score)}`}>
                {score}
              </span>
              <span className="text-[10px] text-muted">健康分</span>
            </div>
            <div>
              <h2 className="text-lg font-semibold text-foreground">系统诊断</h2>
              <p className="mt-1 text-sm text-muted">115 仅检查本机绑定配置，不验证远端文件能否读取。</p>
              <p className={`text-sm font-medium ${healthColor(score)}`}>
                {healthLabel(score)}
              </p>
              {issueCount > 0 ? (
                <p className="text-sm text-amber-500">{issueCount} 项需要处理</p>
              ) : (
                <p className="text-sm text-emerald-500">所有检测项通过</p>
              )}
            </div>
          </div>

          {/* Right: meta + actions */}
          <div className="flex flex-wrap items-center gap-2">
            <div className="rounded-lg bg-background/50 px-3 py-1.5 text-xs text-muted">
              <Monitor className="mr-1.5 inline h-3 w-3" />
              {report.os}/{report.arch}
            </div>
            <div className="rounded-lg bg-background/50 px-3 py-1.5 text-xs text-muted">
              {report.summary.total} 项检测
            </div>
            <button
              onClick={handleCopy}
              className="inline-flex items-center gap-1.5 rounded-lg bg-background/50 px-3 py-1.5 text-xs text-muted hover:text-foreground transition-colors"
            >
              <Copy className="h-3 w-3" />
              {copyFeedback ? "已复制" : "复制报告"}
            </button>
            <button
              onClick={loadReport}
              disabled={loading}
              className="inline-flex items-center gap-1.5 rounded-xl bg-accent/10 px-3 py-2 text-sm font-medium text-accent hover:bg-accent/20 transition-colors disabled:opacity-50"
            >
              <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
              重新检测
            </button>
          </div>
        </div>

        {/* Summary badges */}
        <div className="mt-4 flex flex-wrap gap-2">
          <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/10 px-3 py-1 text-xs font-medium text-emerald-500">
            <CheckCircle className="h-3 w-3" />
            {report.summary.ok} 通过
          </span>
          {report.summary.warnings > 0 && (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-amber-500/10 px-3 py-1 text-xs font-medium text-amber-500">
              <AlertTriangle className="h-3 w-3" />
              {report.summary.warnings} 警告
            </span>
          )}
          {report.summary.errors > 0 && (
            <span className="inline-flex items-center gap-1.5 rounded-full bg-red-500/10 px-3 py-1 text-xs font-medium text-red-500">
              <XCircle className="h-3 w-3" />
              {report.summary.errors} 错误
            </span>
          )}
        </div>
      </div>

      <div className="ys-actions">
        <button className="ys-secondary" onClick={() => onOpenTab('libraries')}>书库与绑定</button>
        <button className="ys-secondary" onClick={() => onOpenTab('logs')}>错误日志</button>
        <button className="ys-secondary" onClick={() => onOpenTab('data-qa')}>数据巡检</button>
      </div>

      <section className="space-y-3">
        <div className="ys-row">
          <h3 className="font-semibold text-foreground">诊断结果</h3>
          {categorized.size > 1 && (
            <select
              aria-label="按诊断类别筛选"
              value={categoryItems ? category : ""}
              onChange={(e) => setCategory(e.target.value as DiagnosticCategory | "")}
            >
              <option value="">全部类别</option>
              {CATEGORIES.map((cat) => categorized.has(cat.key) && (
                <option key={cat.key} value={cat.key}>{cat.label}（{categorized.get(cat.key)?.length}）</option>
              ))}
            </select>
          )}
        </div>
        <ul className="space-y-2">
          {visibleItems.map((item) => (
            <li key={item.id}>
              <CompactItemRow item={item} onNavigateSettings={onOpenTab} />
            </li>
          ))}
        </ul>
      </section>

      {/* Timestamp */}
      <p className="text-xs text-muted text-right">
        检测时间: {new Date(report.generatedAt).toLocaleString("zh-CN")}
      </p>
    </div>
  );
}

function CompactItemRow({
  item,
  onNavigateSettings,
}: {
  item: DiagnosticItem;
  onNavigateSettings: DiagnosticLink;
}) {
  const category = classifyItem(item);
  const needsAction = item.status !== "ok";
  const { detail } = item;
  const hint = diagnosticHint(item) || (needsAction && category === "tools" ? "请检查渲染工具的安装、执行权限和版本。" : "");
  const destination = category === 'cloud' ? ['libraries', 'drive', '检查 115 绑定'] as const
    : item.id.startsWith('scan-dir') ? ['libraries', 'collections', '检查书库目录'] as const
    : category === 'database' ? ['data-qa', '', '数据巡检'] as const
    : category === 'filesystem' || category === 'storage' ? ['data-admin', 'storage', '检查存储与缓存'] as const
    : ['logs', '', '查看错误日志'] as const;

  return (
    <div className={`flex items-start gap-3 rounded-xl px-4 py-3 text-sm text-foreground ${
      needsAction ? `border ${statusBg(item.status)}` : "bg-card"
    }`}>
      <StatusIcon status={item.status} size="mt-0.5 h-4 w-4 shrink-0" />
      <div className="min-w-0 flex-1 space-y-1 [overflow-wrap:anywhere]">
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <span className="sr-only">{item.status === "error" ? "错误" : needsAction ? "警告" : "通过"}</span>
          <span className="font-semibold">{item.name}</span>
          {item.message !== item.name && <span>{item.message}</span>}
        </div>
        {detail && detail !== item.message && <p className="font-mono">{detail}</p>}
        {hint && hint !== item.message && <p>{hint}</p>}
        {needsAction && (
          <div className="ys-actions pt-1">
            <button type="button" className="ys-secondary" onClick={() => onNavigateSettings(destination[0], destination[1])}>
              <ExternalLink className="h-4 w-4" />{destination[2]}
            </button>
            {detail && (
              <button type="button" className="ys-secondary" onClick={() => navigator.clipboard.writeText(detail)}>
                <Copy className="h-4 w-4" />复制路径
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );
}