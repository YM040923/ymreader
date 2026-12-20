"use client";

import { useCallback, useEffect, useState } from "react";
import { ArrowUpRight, Check, Eye, FolderTree, History, Layers, Loader2, Play, RefreshCw, Sparkles } from "lucide-react";
import { apiPath, appPath } from "@/lib/base-path";
import { ScanExclusionsPanel } from "@/components/ScanExclusionsPanel";
import { EbookTypeSettings } from "@/components/SiteSettingsPanel";
import "./ScanRulesPanel.css";

type Scope = "newOnly" | "all";
type Trigger = Scope | "manual";
type Confidence = "low" | "medium" | "high";
type Busy = "save" | "preview" | "apply" | "refresh" | "logs";
type Notice = { error?: boolean; text: string };

interface ScanRules {
  enabled: boolean;
  applyOn: Trigger;
  aiInfer: { enabled: boolean; minConfidence: Confidence; overwriteTitle: boolean };
  directoryOrganize: {
    enabled: boolean;
    mode: "hardlink" | "move";
    strategy: "smartDir" | "flat";
    hardlinkTargetDir: string;
  };
  filters: { includeExt?: string[]; excludeExt?: string[]; includePathRegex?: string; excludePathRegex?: string };
}

interface LatestScan {
  batchId: string;
  added: number;
  finishedAt: number;
}

interface SettingsResponse {
  rules: ScanRules;
  running?: boolean;
  latestScan?: LatestScan;
}

interface Counts {
  total: number;
  inferred: number;
  directoryOrganized: number;
  skipped: number;
  failed: number;
  dryRun: boolean;
}

interface RunResult extends Counts {
  physicalTotal: number;
  aiCandidates: number;
  batchId: string;
  durationMs: number;
  notice?: string;
  errors?: string[];
  plans?: { comicId: string; mode: string; from: string; to: string; targetRoot?: string }[];
}

interface Progress extends Counts {
  running: boolean;
  current: number;
  stageLabel?: string;
  currentDir?: string;
  error?: string;
  manual: boolean;
}

interface OpLog {
  id: number;
  action: string;
  status: string;
  fromValue?: string;
  toValue?: string;
  message?: string;
  createdAt: string;
}

interface RestoreResult {
  total: number;
  restored: number;
  skipped: number;
  samples: { id: string; oldTitle: string; newTitle: string; filename: string }[] | null;
}

// The server omits false booleans. Retain any legacy fields it returns without
// offering switches for physical-volume writes or a second grouping mechanism.
function normalizeRules(value: ScanRules): ScanRules {
  return {
    ...value,
    enabled: !!value.enabled,
    applyOn: value.applyOn || "newOnly",
    aiInfer: {
      ...value.aiInfer,
      enabled: !!value.aiInfer?.enabled,
      minConfidence: value.aiInfer?.minConfidence || "medium",
      overwriteTitle: !!value.aiInfer?.overwriteTitle,
    },
    directoryOrganize: {
      ...value.directoryOrganize,
      enabled: !!value.directoryOrganize?.enabled,
      mode: value.directoryOrganize?.mode === "move" ? "move" : "hardlink",
      strategy: value.directoryOrganize?.strategy || "smartDir",
      hardlinkTargetDir: value.directoryOrganize?.hardlinkTargetDir || "",
    },
    filters: value.filters || {},
  };
}

function requestRules(rules: ScanRules): ScanRules {
  const filters = { ...rules.filters };
  for (const key of ["includeExt", "excludeExt"] as const) {
    if (!filters[key]) continue;
    const values = filters[key].map(value => value.trim()).filter(Boolean);
    if (rules.enabled && values.some(value => !/^\.[^.,，\s/]+$/.test(value))) {
      throw new Error("扩展名请带上英文句点，例如 .cbz,.zip");
    }
    filters[key] = values;
  }
  return { ...rules, filters };
}

async function request<T>(path = "", method = "GET", body?: unknown): Promise<T> {
  const response = await fetch(apiPath(`/api/scan-rules${path}`), {
    credentials: "include", method,
    ...(body === undefined ? {} : {
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  });
  const data = await response.json().catch(() => null);
  if (!response.ok || !data) throw new Error(data?.error || `请求失败（HTTP ${response.status}）`);
  return data as T;
}

function Switch({ label, hint, checked, onChange }: {
  label: string; hint: string; checked: boolean; onChange: (checked: boolean) => void;
}) {
  return (
    <label className="sr-switch">
      <span><strong>{label}</strong><small>{hint}</small></span>
      <input type="checkbox" role="switch" aria-label={label} checked={checked} onChange={e => onChange(e.target.checked)} />
    </label>
  );
}

function Feedback({ notice }: { notice: Notice | null }) {
  return notice ? <p className="sr-feedback" role={notice.error ? "alert" : "status"}>{notice.text}</p> : null;
}

function Result({ result }: { result: RunResult }) {
  const { dryRun, plans, errors } = result;
  return (
    <div className="sr-result">
      <h4>{dryRun ? "预览结果" : "执行结果"} · {result.total} 部作品，{result.physicalTotal} 个文件或散图目录</h4>
      <div className="sr-counts">
        <span>{dryRun ? "AI 候选作品" : "已补全作品"} <b>{dryRun ? result.aiCandidates : result.inferred}</b></span>
        <span>{dryRun ? "计划整理" : "已整理"} <b>{result.directoryOrganized}</b></span>
        <span>跳过 <b>{result.skipped}</b></span>
        <span>失败 <b>{result.failed}</b></span>
      </div>
      {result.notice && <p>{result.notice}</p>}
      {errors?.map((error, i) => <p role="alert" key={i}>{error}</p>)}
      {!!plans?.length && <div className="sr-list">
        <strong>整理路径示例（前 {plans.length} 项）</strong>
        {plans.map(plan => <div key={plan.comicId}>
          <span>{plan.mode === "move" ? "移动" : "硬链接"} · {plan.from}</span>
          <code>→ {plan.mode === "hardlink" && plan.targetRoot ? `${plan.targetRoot.replace(/[\\/]$/, "")}/` : ""}{plan.to}</code>
        </div>)}
      </div>}
      <small>用时 {result.durationMs} 毫秒。跳过和失败按操作计数。</small>
    </div>
  );
}

const actionNames: Record<string, string> = { ai_infer: "AI 作品资料", directory_organize: "文件整理", restore_title: "还原标题" };
const statusNames: Record<string, string> = { success: "成功", failed: "失败", skipped: "跳过", dryRun: "历史预览" };

export function ScanRulesPanel() {
  const [rules, setRules] = useState<ScanRules | null>(null);
  const [saved, setSaved] = useState<ScanRules | null>(null);
  const [loadError, setLoadError] = useState("");
  const [busy, setBusy] = useState<Busy | null>(null);
  const [running, setRunning] = useState(false);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [latest, setLatest] = useState<LatestScan>();
  const [scope, setScope] = useState<Scope>("newOnly");
  const [notice, setNotice] = useState<Notice | null>(null);
  const [result, setResult] = useState<RunResult | null>(null);
  const [logs, setLogs] = useState<OpLog[] | null>(null);
  const [toolsNotice, setToolsNotice] = useState<Notice | null>(null);

  const load = useCallback(async () => {
    setLoadError("");
    try {
      const data = await request<SettingsResponse>();
      const loaded = normalizeRules(data.rules);
      setRules(loaded);
      setSaved(loaded);
      setLatest(data.latestScan);
      setRunning(!!data.running);
    } catch (error) {
      setLoadError(`无法加载入库后操作：${(error as Error).message}`);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  // A progress response can belong to an older run. Only the POST itself
  // releases the manual busy state, including on a failed request.
  const polling = running || busy === "apply" || busy === "preview";
  useEffect(() => {
    if (!polling) return;
    let stopped = false;
    const timer = setInterval(async () => {
      try {
        const p = await request<Progress>("/progress");
        if (stopped) return;
        setProgress(p);
        setRunning(p.running);
        if (!p.running && !p.manual) {
          setNotice({ error: !!p.error || p.failed > 0, text: p.error || `自动任务结束：补全 ${p.inferred} 部，整理 ${p.directoryOrganized} 项，失败 ${p.failed} 项。` });
        }
      } catch (error) {
        if (stopped) return;
        setRunning(false);
        setNotice({ error: true, text: `无法读取进度：${(error as Error).message}` });
      }
    }, 1000);
    return () => { stopped = true; clearInterval(timer); };
  }, [polling]);

  const edit = (patch: Partial<ScanRules>) => {
    if (!rules) return;
    setRules({ ...rules, ...patch });
    setNotice(null);
    setResult(null);
  };

  const refresh = async () => {
    setBusy("refresh");
    setResult(null);
    try {
      const data = await request<SettingsResponse>();
      setLatest(data.latestScan);
      setRunning(!!data.running);
      setNotice({ text: "已刷新最近一次本地扫描的范围，表单未改变。" });
    } catch (error) {
      setNotice({ error: true, text: `刷新失败：${(error as Error).message}` });
    } finally {
      setBusy(null);
    }
  };

  const moving = rules?.directoryOrganize.enabled && rules.directoryOrganize.mode === "move";
  const dirty = JSON.stringify(rules) !== JSON.stringify(saved);
  const locked = !!busy || running;
  const hasAction = rules?.aiInfer.enabled || rules?.directoryOrganize.enabled;
  const noAdditions = scope === "newOnly" && !latest?.added;
  const scopeName = scope === "all" ? "所有已启用的本地书库" : `最近一次本地扫描新增的 ${latest?.added || 0} 项`;

  const save = async () => {
    if (!rules) return;
    if (rules.enabled && (moving || (rules.applyOn === "all" && hasAction))) {
      const warning = [
        rules.applyOn === "all" && "一旦有新增，规则将处理有新增书库内的已有文件。",
        moving && "移动模式会更改原文件或文件夹的路径。",
        "确认保存入库后操作？",
      ].filter(Boolean).join("\n");
      if (!window.confirm(warning)) return;
    }
    setBusy("save");
    setNotice(null);
    try {
      const data = await request<SettingsResponse>("", "PUT", requestRules(rules));
      const next = normalizeRules(data.rules);
      setRules(next);
      setSaved(next);
      setResult(null);
      setNotice({ text: "入库后操作已保存。扫描排除和书库归组未改变。" });
    } catch (error) {
      setNotice({ error: true, text: `保存失败：${(error as Error).message}` });
    } finally {
      setBusy(null);
    }
  };

  const run = async (dryRun: boolean) => {
    if (!rules?.enabled || !hasAction || locked || noAdditions || (!dryRun && dirty)) return;
    if (!dryRun) {
      const actions = [rules.aiInfer.enabled && "调用云端 AI 补全作品资料", rules.directoryOrganize.enabled && (moving ? "移动原文件或文件夹" : "创建硬链接")].filter(Boolean);
      if (!window.confirm(`对${scopeName}中符合筛选条件的记录执行：${actions.join("、")}？`)) return;
    }
    setBusy(dryRun ? "preview" : "apply");
    setProgress(null);
    setNotice(null);
    setResult(null);
    try {
      const data = await request<{ result: RunResult }>(dryRun ? "/preview" : "/apply", "POST", {
        scope,
        scanBatchId: scope === "newOnly" ? latest?.batchId : undefined,
        rules: requestRules(rules),
      });
      const r = data.result;
      setResult(r);
      setNotice({
        error: r.failed > 0,
        text: r.failed ? `${dryRun ? "预览" : "执行"}有 ${r.failed} 项失败，请检查下方详情。`
          : dryRun ? "已按当前表单预览。未调用 AI，也未写入文件、资料、配置或操作日志。" : "已按保存的规则执行。",
      });
      if (!dryRun) setLogs(null);
    } catch (error) {
      setNotice({ error: true, text: `${dryRun ? "预览" : "执行"}失败：${(error as Error).message}` });
    } finally {
      setRunning(false);
      setBusy(null);
    }
  };

  const fetchLogs = async (batchId?: string) => {
    setBusy("logs");
    setToolsNotice(null);
    try {
      const batch = batchId ? `&batchId=${encodeURIComponent(batchId)}` : "";
      const data = await request<{ logs: OpLog[] }>(`/logs?limit=100${batch}`);
      setLogs(data.logs || []);
    } catch (error) {
      setToolsNotice({ error: true, text: `日志加载失败：${(error as Error).message}` });
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="ym-scan-rules">
      <div className="ys-heading"><h2>扫描与整理</h2><p>本地书库入库前先排除路径，再识别文件类型。各分区独立保存，115 使用网盘同步。</p></div>
      <div id="exclusions" className="sr-exclusions"><ScanExclusionsPanel /></div>
      <EbookTypeSettings />
      <section className="sr-grouping" id="grouping">
        <div>
          <h3><Layers />作品归组</h3>
          <p>在书库卡片的更多操作中设置层级与文件夹归组。只改变展示，不移动原件。</p>
        </div>
        <a href={appPath("/settings?tab=libraries")} target="_blank" rel="noreferrer">前往书库管理 <ArrowUpRight /></a>
      </section>
      <div className="ys-heading"><h2>入库后操作</h2><p>预览使用当前表单，不调用 AI、不写入书库；执行使用已保存的规则。</p></div>

      {!rules ? (
        <section className="sr-card">
          {loadError ? <><p role="alert">{loadError}</p><button onClick={load}>重新加载</button></> : <p role="status">正在加载入库后操作…</p>}
        </section>
      ) : (
        <>
          <section className="sr-card" id="processing" aria-label="入库后操作">
            <fieldset disabled={locked}>
              <Switch label="启用入库后操作" checked={rules.enabled} onChange={enabled => edit({ enabled })}
                hint="只处理已启用的本地书库，不处理 115 书库。关闭后不影响扫描排除与归组。" />
              {rules.enabled && <>
                <label className="sr-field">扫描完成后
                  <select value={rules.applyOn} onChange={e => edit({ applyOn: e.target.value as Trigger })}>
                    <option value="newOnly">仅处理本次新增文件</option>
                    <option value="all">处理有新增的书库内全部文件</option>
                    <option value="manual">仅手动执行</option>
                  </select>
                </label>
                <small>{rules.applyOn === "manual" ? "扫描完成后不会自动执行。手动范围在下方选择。"
                  : rules.applyOn === "all" ? "包含这些书库中已入库的旧文件。单库扫描不会处理其他书库；没有新增时不执行。"
                  : "新增按本次实际入库记录计算。原文件更新、书库归属修正都不算新增。"}</small>
                <div className="sr-actions">
                  <button type="button" className="sr-link" onClick={() => edit({
                    applyOn: "newOnly",
                    aiInfer: { ...rules.aiInfer, enabled: true, minConfidence: "medium", overwriteTitle: false },
                    directoryOrganize: { ...rules.directoryOrganize, enabled: true, mode: "hardlink", strategy: "smartDir" },
                  })}>套用预设：仅新增 · AI 补全 + 硬链接</button>
                </div>
                <div className="sr-divider">
                  <h3><Sparkles />作品资料</h3>
                  <Switch label="用 AI 补全作品资料" checked={rules.aiInfer.enabled}
                    hint="执行时按作品把目录名、标题和卷话样本发给云端 AI。只写作品资料和标签，不改分卷标题或文件名。"
                    onChange={enabled => edit({ aiInfer: { ...rules.aiInfer, enabled } })} />
                  {rules.aiInfer.enabled && <div className="sr-options">
                    <label className="sr-field">最低置信度
                      <select value={rules.aiInfer.minConfidence} onChange={e => edit({ aiInfer: { ...rules.aiInfer, minConfidence: e.target.value as Confidence } })}>
                        <option value="high">高</option><option value="medium">中</option><option value="low">低</option>
                      </select>
                    </label>
                    <Switch label="允许替换已有作品标题" checked={rules.aiInfer.overwriteTitle}
                      hint="默认只填空缺。已锁定、手动维护或已由其他来源填写的作品资料会跳过。"
                      onChange={overwriteTitle => edit({ aiInfer: { ...rules.aiInfer, overwriteTitle } })} />
                  </div>}
                </div>
                <div className="sr-divider">
                  <h3><FolderTree />本地文件</h3>
                  <Switch label="整理文件目录" checked={rules.directoryOrganize.enabled}
                    hint="按书库的作品路径整理磁盘文件，与资料补全独立。默认创建硬链接，原文件留在原处。"
                    onChange={enabled => edit({ directoryOrganize: { ...rules.directoryOrganize, enabled, mode: "hardlink" } })} />
                  {rules.directoryOrganize.enabled && <div className="sr-options">
                    <label className="sr-field">整理方式
                      <select value={rules.directoryOrganize.mode} onChange={e => edit({ directoryOrganize: { ...rules.directoryOrganize, mode: e.target.value === "move" ? "move" : "hardlink" } })}>
                        <option value="hardlink">创建硬链接，保留原文件</option>
                        <option value="move">移动原文件或文件夹</option>
                      </select>
                    </label>
                    {moving ? <p className="sr-warning">将直接修改书库中的文件路径并更新阅读引用。请先预览目标路径。</p> :
                      <label className="sr-field">硬链接目标目录
                        <input type="text" value={rules.directoryOrganize.hardlinkTargetDir} placeholder="留空使用默认整理目录" spellCheck={false}
                          onChange={e => edit({ directoryOrganize: { ...rules.directoryOrganize, hardlinkTargetDir: e.target.value } })} />
                        <small>须在扫描目录之外，并与源文件在同一文件系统。预览不测试写入权限或跨盘链接。</small>
                      </label>}
                    <label className="sr-field">没有作品路径时
                      <select value={rules.directoryOrganize.strategy} onChange={e => edit({ directoryOrganize: { ...rules.directoryOrganize, strategy: e.target.value === "flat" ? "flat" : "smartDir" } })}>
                        <option value="smartDir">保留有效目录层级</option><option value="flat">只保留首层目录</option>
                      </select>
                    </label>
                  </div>}
                </div>
                <details className="sr-divider">
                  <summary>入库后筛选条件{Object.values(rules.filters).some(value => value?.length) ? " · 已设置" : ""}</summary>
                  <p>仅筛选要补全资料或整理的文件，不阻止入库。按书库相对路径匹配，条件留空不限。</p>
                  <div className="sr-grid">
                    {(["includeExt", "excludeExt"] as const).map(key => <label key={key} className="sr-field">
                      {key === "includeExt" ? "只处理扩展名" : "跳过扩展名"}
                      <input type="text" placeholder=".cbz,.zip" value={rules.filters[key]?.join(",") || ""} spellCheck={false}
                        onChange={e => edit({ filters: { ...rules.filters, [key]: e.target.value.split(/[,，]/) } })} />
                    </label>)}
                    {(["includePathRegex", "excludePathRegex"] as const).map(key => <label key={key} className="sr-field">
                      {key === "includePathRegex" ? "路径包含正则" : "路径排除正则"}
                      <input type="text" spellCheck={false} value={rules.filters[key] || ""}
                        onChange={e => edit({ filters: { ...rules.filters, [key]: e.target.value } })} />
                    </label>)}
                  </div>
                </details>
              </>}
            </fieldset>
            <div className="sr-actions">
              <button className="sr-primary" disabled={locked || !dirty} onClick={save}>
                {busy === "save" ? <Loader2 className="animate-spin" /> : <Check />}保存入库后操作
              </button>
              {dirty && <small>有未保存的更改{rules.enabled && "，可先预览"}</small>}
              {rules.enabled && !hasAction && <small>请开启至少一项操作后再预览或执行。</small>}
            </div>
            {rules.enabled && hasAction && <div className="sr-divider">
              <h3>预览与手动执行</h3>
              <label className="sr-field">本次范围
                <select disabled={locked} value={scope} onChange={e => { setScope(e.target.value as Scope); setResult(null); setNotice(null); }}>
                  <option value="newOnly">最近一次本地扫描新增（{latest?.added || 0} 项）</option>
                  <option value="all">全部已启用的本地书库</option>
                </select>
              </label>
              {scope === "newOnly" && <div className="sr-actions">
                <small>{latest?.finishedAt ? `${new Date(latest.finishedAt).toLocaleString()} · 新增 ${latest.added} 项。` : "本次启动后尚无本地扫描记录。"}
                  只保留最后一批，空批次也会替换，服务重启后清空。</small>
                <button className="sr-link" onClick={refresh} disabled={locked}><RefreshCw />刷新范围</button>
              </div>}
              <p>预览使用当前表单，不调用 AI，只统计候选作品并检查整理路径。手动执行使用已保存的规则，不改变自动触发方式。</p>
              <div className="sr-actions">
                <button onClick={() => run(true)} disabled={locked || noAdditions}><Eye />预览当前表单</button>
                <button onClick={() => run(false)} disabled={locked || dirty || noAdditions}><Play />{scope === "all" ? "执行全部本地书库" : "执行本批新增"}</button>
              </div>
            </div>}
            {polling && <div role="status" className="sr-progress">
              <Loader2 className="animate-spin" />{busy === "preview" ? "正在预览" : "正在执行"}
              {progress?.running && <><span>{progress.stageLabel} · {progress.current}/{progress.total}</span><small>{progress.currentDir}</small>
                <progress aria-label={progress.stageLabel} value={progress.current} max={Math.max(1, progress.total)} /></>}
            </div>}
            <Feedback notice={notice} />
            {result && <Result result={result} />}
          </section>

          <section id="scan-logs" className="sr-card" aria-label="操作记录">
            <div className="sr-actions">
              <h3><History />操作日志</h3>
              <button disabled={locked} onClick={() => fetchLogs()}>查看最近日志</button>
              {result && !result.dryRun && <button disabled={locked} onClick={() => fetchLogs(result.batchId)}>查看本次执行日志</button>}
              {logs && <button disabled={locked} onClick={() => setLogs(null)}>收起日志</button>}
            </div>
            {logs && <div className="sr-list">
              {!logs.length && <p>暂无操作记录。</p>}
              {logs.map(log => <div key={log.id}>
                <strong>{actionNames[log.action] || log.action} · {statusNames[log.status] || log.status}</strong>
                <small>{new Date(log.createdAt).toLocaleString()}</small>
                {log.fromValue && <code>{log.fromValue}</code>}{log.toValue && <code>→ {log.toValue}</code>}
                {log.message && (log.status !== "success" || !log.toValue) && <p>{log.message}</p>}
              </div>)}
            </div>}
            <Feedback notice={toolsNotice} />
            <div className="ys-actions"><a href={appPath('/settings?tab=data-admin&highlight=titles')}>到数据管理还原历史分卷标题 <ArrowUpRight /></a></div>
          </section>
        </>
      )}
    </div>
  );
}

export function TitleRepairPanel() {
  const [restore, setRestore] = useState<{ mode: 'duplicates' | 'ai'; preview: RestoreResult } | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);
  async function restoreTitles(mode: 'duplicates' | 'ai', dryRun: boolean) {
    if (busy || (!dryRun && restore?.mode !== mode)) return;
    setBusy(true);
    setNotice(null);
    setRestore(null);
    try {
      const progress = await request<Progress>('/progress');
      if (progress.running) throw new Error('入库后操作正在运行，请稍后重试。');
      const { result } = await request<{ result: RestoreResult }>('/restore-titles', 'POST', {
        dryRun, onlyDuplicates: mode === 'duplicates', metadataSources: mode === 'ai' ? ['ai_scan_rules'] : undefined,
      });
      if (dryRun && result.total) setRestore({ mode, preview: result });
      else setNotice({ error: !dryRun && result.restored < result.total,
        text: dryRun ? '没有需要还原的标题。' : `已还原 ${result.restored} 项，共 ${result.total} 项待处理，另跳过 ${result.skipped} 项。` });
    } catch (error) { setNotice({ error: true, text: `还原标题失败：${(error as Error).message}` }); }
    finally { setBusy(false); }
  }
  return <div className="ym-scan-rules" id="titles"><section className="sr-card">
    <h3>还原历史分卷标题</h3>
    <p>按文件名重建全部已启用本地书库的分卷标题，不还原作品资料。先预览再确认，不使用入库后筛选条件。</p>
    <div className="sr-actions">
      <button disabled={busy} onClick={() => restoreTitles('duplicates', true)}>预览重复标题</button>
      <button disabled={busy} onClick={() => restoreTitles('ai', true)}>预览旧版 AI 写入的标题</button>
    </div>
    {busy && <p role="status">正在处理…</p>}
    {restore && <div className="sr-result">
      <h4>{restore.mode === 'duplicates' ? '重复标题' : '旧版 AI 标题'} · 待还原 {restore.preview.total} 项</h4>
      <div className="sr-list">{restore.preview.samples?.map(sample => <div key={sample.id}>
        <small>{sample.filename}</small><span>{sample.oldTitle || '（空）'} → {sample.newTitle}</span>
      </div>)}</div>
      <div className="sr-actions">
        <button onClick={() => setRestore(null)}>取消</button>
        <button className="sr-danger" onClick={() => restoreTitles(restore.mode, false)}>确认还原 {restore.preview.total} 项</button>
      </div>
    </div>}
    <Feedback notice={notice} />
  </section></div>;
}
