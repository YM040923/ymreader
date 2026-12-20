"use client";

import { useEffect, useState } from "react";
import { apiPath } from "@/lib/base-path";
import Link from 'next/link';
import { useLocale, useTranslation } from "@/lib/i18n";
import { useAIStatus } from "@/hooks/useAIStatus";
import styles from "./AISettingsPanel.module.css";

type Presets = Record<string, {
  name: string;
  region: string;
  apiUrl: string;
  defaultModel: string;
  models: string[] | null;
}>;
type Model = { id: string; name?: string; status?: string };
type Profile = {
  id: string;
  name: string;
  cloudProvider: string;
  cloudProtocol?: string;
  cloudApiUrl: string;
  cloudApiKey: string;
  cloudModel: string;
  includeCovers: boolean;
  clearApiKey?: boolean;
};
type Config = {
  enableCloudAI: boolean;
  profiles: Profile[];
  defaultProfileId: string;
  featureProfiles?: Record<string, string>;
  maxTokens: number;
  maxRetries: number;
  enableLocalAI: boolean;
  localEngine: string;
  localBinaryPath: string;
  localModelPath: string;
  localHost: string;
  localPort: number;
  contextSize: number;
  threads: number;
  gpuLayers: string;
};
type LocalStatus = { running: boolean; error?: string; modelPath?: string; uptime?: string; pid?: number };
type Notice = { error?: boolean; text: string };
type Capability = "text" | "translation" | "image" | "stream";
const protocols: Record<string, string> = {
  auto: "Auto", chat_completions: "Chat Completions", responses: "Responses",
  anthropic: "Anthropic Messages", gemini: "Gemini",
};
const features = [
  ["text", "文本、标签与资料整理", "Text, tags & metadata"],
  ["image", "识别、封面与图片翻译", "Recognition, covers & page translation"],
  ["translation", "文本与资料翻译", "Text & metadata translation"],
  ["recommendation", "推荐理由与阅读目标", "Recommendations & goals"],
  ["chat", "文字对话", "Text chat"],
  ["summary", "摘要、回顾与阅读分析", "Summaries, recaps & insights"],
  ["search", "语义搜索", "Semantic search"],
  ["audiobook", "有声书", "Audiobooks"],
];
const message = (err: unknown) => err instanceof Error ? err.message : String(err);

async function request<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  const res = await fetch(apiPath(`/api/ai/${path}`), {
    method,
    ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  });
  const data = await res.json().catch(() => null);
  if (!res.ok || !data || data.success === false || (data.error && path !== "local/status")) {
    const detail = [data?.statusCode ? `HTTP ${data.statusCode}` : "", data?.errorType,
      data?.requestId ? `request_id: ${data.requestId}` : ""].filter(Boolean).join(" · ");
    throw new Error([data?.error || `HTTP ${res.status} · Invalid response`, detail].filter(Boolean).join(" · "));
  }
  return data as T;
}

function Feedback({ notice }: { notice?: Notice }) {
  return notice ? <p className={notice.error ? styles.error : styles.note} role={notice.error ? "alert" : "status"}>
    {notice.error && <strong>! </strong>}{notice.text}
  </p> : null;
}

function profileLabel(p: Profile) {
  return `${p.name || p.cloudProvider} · ${p.cloudModel || "—"}`;
}

export function AISettingsPanel() {
  const en = useLocale().locale === "en";
  const t = useTranslation().ai;
  const { refreshAIStatus } = useAIStatus();
  const [saved, setSaved] = useState<Config>();
  const [draft, setDraft] = useState<Config>();
  const [presets, setPresets] = useState<Presets>({});
  const [selected, setSelected] = useState("");
  const [loadingError, setLoadingError] = useState("");
  const [reload, setReload] = useState(0);
  const [busy, setBusy] = useState("");
  const [notice, setNotice] = useState<Notice>();
  const [local, setLocal] = useState<LocalStatus>({ running: false });
  const [localNotice, setLocalNotice] = useState<Notice>();

  useEffect(() => {
    let active = true;
    setLoadingError("");
    request<Config & { providerPresets: Presets; localRunning: boolean }>("settings").then((data) => {
      if (!active) return;
      const { providerPresets, localRunning, ...cfg } = data;
      if (!providerPresets || !cfg.profiles?.some(p => p.id === cfg.defaultProfileId)) {
        throw new Error(en ? "Incomplete AI settings. Reload after updating the server." : "未读到完整的 AI 设置，请确认服务端版本后重试。");
      }
      setPresets(providerPresets);
      setLocal({ running: localRunning, modelPath: cfg.localModelPath });
      setSaved(cfg);
      setDraft(cfg);
      setSelected(cfg.defaultProfileId);
    }).catch(err => { if (active) setLoadingError(message(err)); });
    return () => { active = false; };
  }, [reload]);

  if (loadingError) return <div className={styles.panel}>
    <Feedback notice={{ error: true, text: loadingError }} />
    <button type="button" onClick={() => setReload(v => v + 1)}>{en ? "Retry" : "重试"}</button>
  </div>;
  if (!draft || !saved) return <p role="status">{en ? "Loading AI settings…" : "正在读取 AI 设置…"}</p>;

  const cfg = draft;
  const current = cfg.profiles.find(p => p.id === selected)!;
  const primary = cfg.profiles.find(p => p.id === cfg.defaultProfileId)!;
  const active = saved.profiles.find(p => p.id === saved.defaultProfileId)!;
  const routes = cfg.featureProfiles || {};
  const inUse = current.id === primary.id || Object.values(routes).includes(current.id);
  const patch = (fields: Partial<Config>) => {
    setDraft({ ...cfg, ...fields });
    setNotice(undefined);
  };
  function addProfile() {
    const id = `profile-${Date.now()}`;
    const p: Profile = { id, name: `${en ? "Service" : "服务"} ${cfg.profiles.length + 1}`,
      cloudProvider: "compatible", cloudProtocol: "auto", cloudApiUrl: "", cloudApiKey: "", cloudModel: "", includeCovers: false };
    patch({ profiles: [...cfg.profiles, p] });
    setSelected(id);
  }
  function removeProfile() {
    if (inUse || !confirm(en ? `Remove ${current.name} and its key on save?` : `保存时移除“${current.name}”及其密钥？`)) return;
    patch({ profiles: cfg.profiles.filter(p => p.id !== current.id) });
    setSelected(primary.id);
  }
  async function save() {
    setBusy("save");
    setNotice(undefined);
    try {
      const result = await request<{ success: boolean; settings: Config }>("settings", "PUT", cfg);
      if (!result.success || !result.settings?.profiles?.some(p => p.id === selected)) {
        throw new Error(en ? "Save not confirmed. Reload to verify." : "保存结果未确认，请刷新核对。");
      }
      // Replace newly pasted credentials with the server's masked copy.
      setDraft(result.settings);
      setSaved(result.settings);
      setNotice({ text: en ? "Settings saved" : "设置已保存" });
      refreshAIStatus();
    } catch (err) {
      setNotice({ error: true, text: `${en ? "Save failed" : "保存失败"} · ${message(err)}` });
    } finally { setBusy(""); }
  }
  async function localAction(action: "start" | "stop" | "test" | "status") {
    setBusy(`local-${action}`);
    setLocalNotice(undefined);
    try {
      if (action === "start") {
        const { enableLocalAI, localEngine, localBinaryPath, localModelPath, localHost, localPort, contextSize, threads, gpuLayers } = cfg;
        const localFields = { enableLocalAI, localEngine, localBinaryPath, localModelPath, localHost, localPort, contextSize, threads, gpuLayers };
        await request("local/config", "PUT", localFields);
        setSaved(prev => prev && ({ ...prev, ...localFields }));
        refreshAIStatus();
      }
      if (action !== "status") {
        const result = await request<{ message: string }>(`local/${action}`, "POST");
        setLocalNotice({ text: result.message });
      }
      setLocal(await request<LocalStatus>("local/status"));
    } catch (err) {
      setLocalNotice({ error: true, text: message(err) });
    } finally { setBusy(""); }
  }

  return <div className={styles.panel}>
    <div className="ys-heading">
      <h2>{en ? 'AI services' : 'AI 服务'}</h2>
      <p>{en ? 'Manage site-wide connections. Testing the current form does not save it.' : '管理全站服务连接。测试使用当前表单，不会自动保存。'}</p>
      <div className="ys-actions mt-3">
        <Link href="/settings?tab=users&highlight=users">{en ? 'User access' : '用户授权'}</Link>
        <Link href="/settings?tab=reader&highlight=tools">{en ? 'Reader tools' : '阅读器按钮'}</Link>
        <Link href="/settings?tab=scan-rules&highlight=processing">{en ? 'After scanning' : '入库后识别'}</Link>
      </div>
    </div>
    <fieldset disabled={!!busy} className={styles.form}>
      <section id="cloud">
        <div className={styles.row}>
          <h3>{t.cloudAI}</h3>
          <label className={styles.toggle}><input type="checkbox" checked={cfg.enableCloudAI} onChange={e => patch({ enableCloudAI: e.target.checked })} />
            {en ? "Enable cloud AI" : "启用云端 AI"}</label>
        </div>
        <p className={styles.note}>{en ? "Saved default: " : "当前云端默认："}
          <strong>{!saved.enableCloudAI ? (en ? "Off" : "未启用") : profileLabel(active)}</strong>
          {saved.enableCloudAI && ` · ${presets[active.cloudProvider]?.name || active.cloudProvider} · ${protocols[active.cloudProtocol || "auto"]}`}
        </p>
        {saved.enableLocalAI && local.running && <p className={styles.note}>{en ? "Local model first for regular calls; streams use cloud AI." : "普通请求优先使用运行中的本地模型；流式请求使用云端。"}</p>}
        {cfg.enableCloudAI && <>
          <div className={styles.serviceRow}>
            {cfg.profiles.length === 1 ? <label>{en ? "Service name" : "服务名称"}
              <input value={current.name} maxLength={80} onChange={e => patch({ profiles: [{ ...current, name: e.target.value }] })} />
            </label> : <label>{en ? "Editing service" : "正在编辑的服务"}
              <select value={selected} onChange={e => setSelected(e.target.value)}>
                {cfg.profiles.map(p => <option key={p.id} value={p.id}>{profileLabel(p)}{p.id === primary.id ? (en ? " (default)" : "（默认）") : ""}</option>)}
              </select>
            </label>}
            <button type="button" onClick={addProfile}>{en ? "Add service" : "新增服务"}</button>
          </div>
          {cfg.profiles.length > 1 && <div className={styles.row}>
            <label className={styles.grow}>{en ? "Service name" : "服务名称"}
              <input value={current.name} maxLength={80} onChange={e => patch({ profiles: cfg.profiles.map(p => p.id === selected ? { ...p, name: e.target.value } : p) })} />
            </label>
            {current.id !== primary.id && <button type="button" onClick={() => patch({ defaultProfileId: selected })}>{en ? "Set as default" : "设为默认"}</button>}
            <button type="button" disabled={inUse} title={inUse ? (en ? "Change the default and feature selections first" : "请先解除默认和功能分配") : ""} onClick={removeProfile}>{en ? "Remove" : "移除"}</button>
          </div>}
          <CloudEditor key={selected} profile={current} stored={saved.profiles.find(p => p.id === selected)} presets={presets}
            busy={busy} setBusy={setBusy} update={p => patch({ profiles: cfg.profiles.map(old => old.id === selected ? p : old) })} />
          <details>
            <summary>{en ? "Services by feature" : "按功能选择服务"} · {profileLabel(primary)}</summary>
            <p className={styles.note}>{en ? "Unassigned features inherit the default. Requests with images use the image service." : "未指定的功能继承默认服务；请求中有图片时使用图片服务。"}</p>
            <div className={styles.grid}>
              {features.map(([id, zh, english]) => <label key={id}>{en ? english : zh}
                <select value={routes[id] || ""} onChange={e => patch({ featureProfiles: { ...routes, [id]: e.target.value } })}>
                  <option value="">{en ? "Inherit" : "继承默认"} · {primary.name}</option>
                  {cfg.profiles.map(p => <option key={p.id} value={p.id}>{profileLabel(p)}</option>)}
                </select>
              </label>)}
            </div>
          </details>
          <details>
            <summary>{t.advancedSettings}</summary>
            <div className={styles.grid}>
              <label>{t.maxTokens}<input type="number" min={1} value={cfg.maxTokens || ""} placeholder="2000" onChange={e => patch({ maxTokens: Number(e.target.value) })} /></label>
              <label>{t.maxRetries}<select value={cfg.maxRetries} onChange={e => patch({ maxRetries: Number(e.target.value) })}>
                {[0, 1, 2].map(v => <option key={v}>{v}</option>)}
              </select></label>
            </div>
            <label className={styles.toggle}><input type="checkbox" checked={current.includeCovers} onChange={e => patch({ profiles: cfg.profiles.map(p => p.id === selected ? { ...p, includeCovers: e.target.checked } : p) })} />
              {en ? "Include covers in metadata completion and duplicate checks when this is the image service" : "此服务用于图片时，资料补全与查重也附带封面"}</label>
          </details>
        </>}
      </section>

      <section id="localAI">
        <div className={styles.row}>
          <h3>{t.localAI}</h3>
          <label className={styles.toggle}><input type="checkbox" checked={cfg.enableLocalAI} onChange={e => patch({ enableLocalAI: e.target.checked })} />{en ? "Enable local AI" : "启用本地模型"}</label>
        </div>
        {(cfg.enableLocalAI || local.running) && <>
          <p className={styles.note}>{local.running ? [t.localRunning, local.modelPath, local.pid && `PID ${local.pid}`, local.uptime].filter(Boolean).join(" · ") : t.localStopped}</p>
          {local.error && <Feedback notice={{ error: true, text: local.error }} />}
          {cfg.enableLocalAI && <>
            <p className={styles.note}>{en ? "Regular calls try the running local model first, then cloud if enabled. Some features require cloud AI. Local test checks service health only." : "普通请求优先使用运行中的本地模型，失败后可回退到已启用的云端。部分功能需启用云端；本地测试只检查服务健康状态。"}</p>
            <label>{t.llamaServerPath}<input value={cfg.localBinaryPath} onChange={e => patch({ localBinaryPath: e.target.value })} placeholder="/opt/llama-server" /></label>
            <label>{t.modelPath}<input value={cfg.localModelPath} onChange={e => patch({ localModelPath: e.target.value })} placeholder="/models/model.gguf" /></label>
            <details>
              <summary>{t.localAdvanced}</summary>
              <div className={styles.grid}>
                <label>{t.localPort}<input type="number" min={1024} max={65535} value={cfg.localPort || ""} onChange={e => patch({ localPort: Number(e.target.value) })} /></label>
                <label>{t.contextSize}<input type="number" min={1} value={cfg.contextSize || ""} onChange={e => patch({ contextSize: Number(e.target.value) })} /></label>
                <label>{t.threads}<input type="number" min={0} value={cfg.threads} onChange={e => patch({ threads: Number(e.target.value) })} /></label>
                <label>{t.gpuLayers}<input value={cfg.gpuLayers} placeholder="auto" onChange={e => patch({ gpuLayers: e.target.value })} /></label>
              </div>
            </details>
          </>}
          <div className={styles.actions}>
            {local.running ? <button type="button" onClick={() => localAction("stop")}>{t.stopLocal}</button> :
              <button type="button" disabled={!cfg.localBinaryPath || !cfg.localModelPath} onClick={() => localAction("start")}>{en ? "Save local & start" : "保存本地配置并启动"}</button>}
            <button type="button" disabled={!local.running} onClick={() => localAction("test")}>{en ? "Local health check" : "测试本地连接"}</button>
            <button type="button" onClick={() => localAction("status")}>{en ? "Refresh status" : "刷新状态"}</button>
          </div>
          <Feedback notice={localNotice} />
        </>}
      </section>
      <div className={styles.row}>
        <div className={styles.grow}>
          {notice ? <Feedback notice={notice} /> : draft !== saved && <p className={styles.note}>{en ? "Unsaved changes" : "修改尚未保存"}</p>}
        </div>
        <button type="button" className={styles.primary} onClick={save}>{busy === "save" ? t.saving : t.saveSettings}</button>
      </div>
    </fieldset>
    <div id="advanced" className="ys-stack"><Usage /><Prompts /></div>
  </div>;
}

function CloudEditor({ profile: p, stored, presets, busy, setBusy, update }: {
  profile: Profile; stored?: Profile; presets: Presets; busy: string;
  setBusy: (action: string) => void; update: (profile: Profile) => void;
}) {
  const en = useLocale().locale === "en";
  const t = useTranslation().ai;
  const [models, setModels] = useState<Model[]>();
  const [search, setSearch] = useState("");
  const [listError, setListError] = useState("");
  const [showInput, setShowInput] = useState(false);
  const [checks, setChecks] = useState<Partial<Record<Capability, Notice>>>({});
  const preset = presets[p.cloudProvider];
  const available: Model[] = models || (preset?.models || []).map(id => ({ id }));
  const filtered = available.filter(m => `${m.id} ${m.name || ""}`.toLowerCase().includes(search.trim().toLowerCase()));
  const hasStored = !!stored && stored.cloudProvider === p.cloudProvider && stored.cloudApiUrl === p.cloudApiUrl.trim() && !!stored.cloudApiKey;
  const usingStored = hasStored && !p.clearApiKey && (!p.cloudApiKey || p.cloudApiKey === "****");
  const canList = !!(p.cloudApiUrl.trim() || preset?.apiUrl) && (usingStored || (!!p.cloudApiKey.trim() && !p.cloudApiKey.includes("****")));
  const tests: [Capability, string][] = [["text", en ? "Text" : "文本"], ["translation", en ? "JSON translation" : "结构化翻译"],
    ["image", en ? "Image" : "图片识别"], ["stream", en ? "Stream" : "流式输出"]];
  function change(fields: Partial<Profile>) {
    const next = { ...p, ...fields };
    if (next.cloudProvider !== p.cloudProvider || next.cloudApiUrl !== p.cloudApiUrl) {
      // Do not carry even a newly pasted key to a different service.
      setShowInput(false);
      next.cloudApiKey = "";
      next.clearApiKey = false;
      next.includeCovers = false;
    }
    if (fields.cloudModel === undefined || fields.cloudProvider !== undefined) {
      setModels(undefined);
      setSearch("");
      setListError("");
    }
    setChecks({});
    update(next);
  }
  function chooseVendor(id: string) {
    const vendor = presets[id];
    change({ cloudProvider: id, cloudApiUrl: vendor.apiUrl, cloudModel: vendor.defaultModel,
      cloudProtocol: "auto", name: !p.name || p.name === preset?.name ? vendor.name : p.name });
  }
  async function discover() {
    setBusy("models");
    setListError("");
    try {
      const result = await request<{ models: Model[]; source: string }>("models", "POST", p);
      if (result.source !== "provider" || !Array.isArray(result.models) || !result.models.some(m => m.id)) {
        throw new Error(t.noModelsFound);
      }
      // Refresh only the suggestions. A missing selection is still a valid manual ID.
      setModels(result.models.filter(m => m.id));
      setSearch("");
    } catch (err) { setListError(message(err)); }
    finally { setBusy(""); }
  }
  async function test(capability: Capability) {
    setBusy(capability);
    setChecks(prev => ({ ...prev, [capability]: undefined }));
    try {
      const result = await request<{ success: boolean; capability: string; protocol: string; model: string }>("test", "POST", { ...p, capability });
      if (!result.success || result.capability !== capability || result.model !== p.cloudModel.trim()) throw new Error(t.connectionFailed);
      setChecks(prev => ({ ...prev, [capability]: { text: `${en ? "Passed" : "通过"} · ${protocols[result.protocol] || result.protocol}` } }));
    } catch (err) {
      setChecks(prev => ({ ...prev, [capability]: { error: true, text: message(err) } }));
    } finally { setBusy(""); }
  }
  return <div className={styles.editor}>
    <div className={styles.grid}>
      <label>1. {t.provider}
        <select value={p.cloudProvider} onChange={e => chooseVendor(e.target.value)}>
          {!preset && <option value={p.cloudProvider}>{p.cloudProvider}</option>}
          <option value="compatible">{t.customProvider}</option>
          {["international", "china"].map(region => <optgroup key={region} label={region === "international" ? t.internationalProviders : t.chinaProviders}>
            {Object.entries(presets).filter(([id, item]) => id !== "compatible" && item.region === region).map(([id, item]) => <option key={id} value={id}>{item.name}</option>)}
          </optgroup>)}
        </select>
      </label>
      <label>{en ? "API protocol" : "接口协议"}
        <select value={p.cloudProtocol || "auto"} onChange={e => change({ cloudProtocol: e.target.value })}>
          {Object.entries(protocols).map(([id, name]) => <option key={id} value={id}>{id === "auto" ? (en ? "Auto · URL or preset" : "自动 · 按地址或预设") : name}</option>)}
        </select>
      </label>
    </div>
    <label>{en ? "Service address · base or full endpoint" : "服务地址 · 基础地址或完整接口"}
      <input type="url" spellCheck={false} autoComplete="off" placeholder={preset?.apiUrl || "https://api.example.com/v1"} value={p.cloudApiUrl}
        onChange={e => change({ cloudApiUrl: e.target.value })} />
    </label>
    {preset?.apiUrl && p.cloudApiUrl !== preset.apiUrl && <div className={styles.actions}>
      <button type="button" onClick={() => change({ cloudApiUrl: preset.apiUrl })}>{en ? "Use preset address" : "使用预设地址"}</button>
    </div>}
    <div className={styles.keyRow}>
      <label>2. API Key
        <input type={showInput && !usingStored ? 'text' : 'password'} autoComplete="new-password" spellCheck={false} autoCapitalize="none"
          placeholder={usingStored ? (en ? "Saved · paste to replace" : "已保存，粘贴新密钥可替换") : (en ? "Paste this service’s key" : "粘贴此服务的密钥")}
          value={p.cloudApiKey === "****" ? "" : p.cloudApiKey} onChange={e => change({ cloudApiKey: e.target.value.trim(), clearApiKey: false })} />
      </label>
      <button type="button" disabled={!p.cloudApiKey || usingStored} onClick={() => setShowInput(v => !v)}>
        {showInput && !usingStored ? (en ? 'Hide' : '隐藏') : (en ? 'Show' : '显示')}
      </button>
    </div>
    {stored?.cloudApiKey && !hasStored && <p className={styles.note}>{en ? "Address or vendor changed. Re-enter the key, or add a service to keep the old one." : "地址或服务商已更改，请重新填写密钥。如需保留原配置，请新增服务。"}</p>}
    {hasStored && <label className={styles.toggle}><input type="checkbox" checked={!!p.clearApiKey} onChange={e => change({ cloudApiKey: "", clearApiKey: e.target.checked })} />{en ? "Remove saved key on save" : "保存时移除此服务的密钥"}</label>}
    <div className={styles.serviceRow}>
      <label>3. {en ? "Model ID · type or choose below" : "模型 ID · 手动填写或从下方选择"}
        <input spellCheck={false} autoComplete="off" value={p.cloudModel} placeholder={t.manualModelPlaceholder} onChange={e => change({ cloudModel: e.target.value })} />
      </label>
      <button type="button" disabled={!canList} onClick={discover}>{busy === "models" ? (en ? "Loading…" : "读取中…") : t.fetchModels}</button>
    </div>
    {!!available.length && <div className={styles.grid}>
      <label>{en ? "Search models" : "搜索模型"}
        <input type="search" value={search} placeholder={en ? "Filter by ID or name" : "按 ID 或名称筛选"} onChange={e => setSearch(e.target.value)} />
      </label>
      <label>{models ? (en ? "Service models" : "服务返回的模型") : t.presetModels} · {filtered.length}
        <select value="" disabled={!filtered.length} onChange={e => { if (e.target.value) change({ cloudModel: e.target.value }); }}>
          <option value="">{filtered.length ? (en ? "Choose to fill model ID" : "选择后填入模型 ID") : t.noModelsFound}</option>
          {filtered.map(m => <option value={m.id} key={m.id}>{[m.id, m.name !== m.id && m.name, m.status === 'pre-offline' ? (en ? 'Retiring soon' : '即将下线') : m.status].filter(Boolean).join(" · ")}</option>)}
        </select>
      </label>
    </div>}
    {listError && <Feedback notice={{ error: true, text: `${listError} · ${en ? "The model ID is unchanged. You can enter it manually." : "模型 ID 未更改，可手动填写。"}` }} />}
    {models && p.cloudModel && !models.some(m => m.id === p.cloudModel.trim()) && <p className={styles.note}>{en ? "Current ID not listed; kept as entered." : "当前模型不在列表内，已保留手填 ID。"}</p>}
    <div>
      <h4>{en ? "Optional cloud tests" : "云端测试（可选）"} · {profileLabel(p)}</h4>
      <p className={styles.note}>{en ? "Each click sends one sample to this draft, not the local model. Image uses a built-in two-color PNG. No books are sent. Charges may apply." : "点击一项仅向当前填写的云端服务发送一次示例，不走本地模型。图片使用内置双色小图，不发送书库内容。服务商可能计费。"}</p>
    </div>
    <div className={styles.tests}>
      {tests.map(([id, label]) => <div key={id}>
        <button type="button" disabled={!canList || !p.cloudModel.trim()} onClick={() => test(id)}>{busy === id ? t.testing : label}</button>
        <Feedback notice={checks[id]?.error ? undefined : checks[id]} />
      </div>)}
    </div>
    {tests.map(([id, label]) => checks[id]?.error && <Feedback key={id} notice={{ error: true, text: `${label} · ${checks[id]?.text}` }} />)}
  </div>;
}

type Stats = {
  totalCalls: number; successCalls: number; failedCalls: number; totalTokens: number; avgDurationMs: number;
  byScenario: Record<string, number>;
  records: Array<{ timestamp: string; scenario: string; provider: string; model: string; protocol?: string;
    success: boolean; errorType?: string; totalTokens: number; durationMs: number }>;
};

function Usage() {
  const t = useTranslation().ai;
  const en = useLocale().locale === "en";
  const [stats, setStats] = useState<Stats>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function load(reset = false) {
    if (reset && !confirm(t.resetUsageConfirm)) return;
    setBusy(true);
    setError("");
    try {
      if (reset) await request("usage", "DELETE");
      setStats(await request<Stats>("usage"));
    } catch (err) { setError(message(err)); }
    finally { setBusy(false); }
  }
  return <details onToggle={e => { if (e.currentTarget.open) void load(); }}>
    <summary>{t.usage}</summary>
    {error && <Feedback notice={{ error: true, text: error }} />}
    {stats && (stats.totalCalls ? <>
      <p>{t.totalCalls} {stats.totalCalls} · {t.successCalls} {stats.successCalls} · {t.failedCalls} {stats.failedCalls} · {t.totalTokens} {stats.totalTokens.toLocaleString()} · {t.avgDuration} {Math.round(stats.avgDurationMs)} ms</p>
      <p className={styles.note}>{Object.entries(stats.byScenario).map(([id, n]) => `${id} ${n}`).join(" · ")}</p>
      <h4>{t.recentCalls}</h4>
      <ol className={styles.history}>
        {stats.records.slice().reverse().map((r, i) => <li key={i}>
          <strong>{r.scenario} · {r.provider} / {r.model}</strong> {r.protocol} · {r.success ? t.successCalls : r.errorType || t.failedCalls}
          <p className={styles.note}>{new Date(r.timestamp).toLocaleString()} · {r.totalTokens} tokens · {r.durationMs} ms</p>
        </li>)}
      </ol>
    </> : <p className={styles.note}>{t.noUsageData}</p>)}
    <div className={styles.actions}>
      <button type="button" disabled={busy} onClick={() => load()}>{en ? "Refresh" : "刷新"}</button>
      <button type="button" disabled={busy || !stats?.totalCalls} onClick={() => load(true)}>{t.resetUsage}</button>
    </div>
  </details>;
}

type Templates = Record<string, { system: string; user: string }>;
const promptLabels: Record<string, [string, string]> = {
  summary: ["摘要生成", "Summary"], parseFilename: ["文件名解析", "Parse filename"], suggestTags: ["标签建议", "Tag suggestions"],
  coverAnalysis: ["封面分析", "Cover analysis"], recommendReason: ["推荐理由", "Recommendation reason"], translate: ["元数据翻译", "Translation"],
};
function Prompts() {
  const en = useLocale().locale === "en";
  const [templates, setTemplates] = useState<Templates>();
  const [defaults, setDefaults] = useState<Templates>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<Notice>();
  async function edit(method: "GET" | "PUT" | "DELETE") {
    if (method === "DELETE" && !confirm(en ? "Reset all prompts to defaults?" : "将所有提示词恢复为默认值？")) return;
    setBusy(true);
    setNotice(undefined);
    try {
      if (method !== "GET") {
        await request("prompts", method, method === "PUT" ? templates : undefined);
        setNotice({ text: en ? "Prompts saved" : "提示词已保存" });
      }
      if (method !== "PUT") {
        const data = await request<{ templates: Templates; defaults: Templates }>("prompts");
        setTemplates(data.templates);
        setDefaults(data.defaults);
      }
    } catch (err) { setNotice({ error: true, text: message(err) }); }
    finally { setBusy(false); }
  }
  return <details onToggle={e => { if (e.target === e.currentTarget && e.currentTarget.open && !templates) void edit("GET"); }}>
    <summary>{en ? "Prompt templates" : "提示词模板"}</summary>
    <p className={styles.note}>{en ? "Leave blank to use the default. Save prompts separately." : "留空使用默认模板。提示词需单独保存。"}</p>
    {templates && <fieldset disabled={busy}>
      {Object.entries(promptLabels).map(([id, labels]) => <details key={id}>
        <summary>{labels[en ? 1 : 0]}{(templates[id]?.system || templates[id]?.user) && (en ? " · Edited" : " · 已自定义")}</summary>
        {(["system", "user"] as const).map(field => <label key={field}>{field === "system" ? "System Prompt" : "User Prompt"}
          <textarea rows={4} value={templates[id]?.[field] || ""} placeholder={defaults?.[id]?.[field]} onChange={e => {
            setTemplates({ ...templates, [id]: { ...templates[id], [field]: e.target.value } });
            setNotice(undefined);
          }} />
        </label>)}
      </details>)}
      <div className={styles.actions}>
        <button type="button" onClick={() => edit("PUT")}>{en ? "Save prompts" : "保存提示词"}</button>
        <button type="button" onClick={() => edit("DELETE")}>{en ? "Reset to defaults" : "恢复默认"}</button>
      </div>
    </fieldset>}
    <Feedback notice={notice} />
  </details>;
}
