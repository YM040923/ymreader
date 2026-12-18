"use client";

import { useEffect, useRef, useState } from "react";
import { Languages, Loader2, X, ChevronDown, ChevronUp } from "lucide-react";
import { apiPath } from "@/lib/base-path";
import { useTranslation } from "@/lib/i18n";
import styles from "./ReaderPanels.module.css";

interface TranslatedBubble {
  original: string;
  translated: string;
  position: string;
  type: string;
  speaker: string;
}

interface PageTranslation {
  bubbles: TranslatedBubble[];
  rawText: string;
  summary: string;
}

interface PageTranslateOverlayProps {
  comicId: string;
  pageIndex: number;
  pageLabel: string;
  locale: string;
  open: boolean;
  onOpen: () => void;
  onClose: () => void;
}

const TYPE_LABELS: Record<string, { zh: string; en: string }> = {
  dialog: { zh: "对话", en: "Dialog" },
  narration: { zh: "旁白", en: "Narration" },
  sfx: { zh: "音效", en: "SFX" },
  sign: { zh: "文字", en: "Sign" },
  thought: { zh: "心声", en: "Thought" },
};

export default function PageTranslateOverlay({
  comicId, pageIndex, pageLabel, locale, open, onOpen, onClose,
}: PageTranslateOverlayProps) {
  const t = useTranslation();
  const en = locale === "en";
  const label = en ? "Translate current page" : "翻译当前页";
  const [translation, setTranslation] = useState<PageTranslation | null>(null);
  const [loading, setLoading] = useState(false);
  const [collapsed, setCollapsed] = useState(false);
  const [error, setError] = useState("");
  const [source, setSource] = useState(pageLabel);
  const trigger = useRef<HTMLButtonElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    close.current?.focus({ preventScroll: true });
    return () => trigger.current?.focus({ preventScroll: true });
  }, [open]);

  async function handleTranslate() {
    if (loading) return;
    setLoading(true);
    setError("");
    setTranslation(null);
    // The reader can move while this non-modal tool is open. Label the requested page.
    setSource(pageLabel);
    onOpen();
    setCollapsed(false);
    try {
      const res = await fetch(apiPath(`/api/comics/${comicId}/ai-translate-page`), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ pageIndex, targetLang: locale }),
      });
      const data = await res.json().catch(() => null);
      if (!res.ok || !data?.translation) throw new Error(data?.error || t.reader.loadError);
      setTranslation(data.translation);
    } catch (err) {
      setError(err instanceof Error ? err.message : t.reader.loadError);
    } finally {
      setLoading(false);
    }
  }

  return <>
    <button type="button" ref={trigger} className={styles.launch} title={label} aria-label={label} aria-expanded={open}
      aria-disabled={loading} onClick={handleTranslate}>
      {loading ? <Loader2 className={styles.spinner} /> : <Languages />}
    </button>
    {open && <div role="dialog" aria-label={t.readerOptions.showTranslate} className={`${styles.panel} ${styles.floating}`}
      data-reader-panel="translate" onWheel={event => event.stopPropagation()}
      onKeyDown={event => { if (event.key !== "Escape") event.stopPropagation(); }}>
      <header className={styles.header}>
        <div className={styles.heading}>
          <div className={styles.line}>
            <Languages /><h2>{t.readerOptions.showTranslate}</h2>
            {translation?.bubbles && <span className={styles.count}>{translation.bubbles.length}</span>}
          </div>
          <p title={source}>{source}</p>
        </div>
        <button type="button" className={styles.iconButton} aria-expanded={!collapsed} aria-controls="comic-translation"
          aria-label={collapsed ? (en ? "Expand" : "展开") : t.common.collapse} onClick={() => setCollapsed(value => !value)}>
          {collapsed ? <ChevronUp /> : <ChevronDown />}
        </button>
        <button type="button" ref={close} className={styles.iconButton} aria-label={t.common.close} onClick={onClose}><X /></button>
      </header>
      <div hidden={collapsed} id="comic-translation" className={styles.body}>
        {loading && <div className={styles.loading} role="status">
          <Loader2 className={styles.spinner} />{en ? "Detecting and translating text…" : "正在识别并翻译页面文字…"}
        </div>}
        {error && <div className={styles.warning} role="alert">
          <p>{error}</p>
          <button type="button" className={styles.action} onClick={handleTranslate}>{source === pageLabel ? t.reader.retry : label}</button>
        </div>}
        {translation && <div className={styles.translation}>
          {translation.summary && <p>{translation.summary}</p>}
          {translation.bubbles?.map((bubble, index) => {
            const type = TYPE_LABELS[bubble.type] || TYPE_LABELS.dialog;
            return <article key={index}>
              <div className={styles.bubbleMeta}>
                <strong>{en ? type.en : type.zh}</strong>
                {bubble.speaker && <bdi>{bubble.speaker}</bdi>}
                <span>{bubble.position}</span>
              </div>
              <p dir="auto" className={styles.hint}>{bubble.original}</p>
              <p dir="auto">{bubble.translated}</p>
            </article>;
          })}
          {!translation.bubbles?.length && <p className={styles.hint}>
            {translation.rawText || (en ? "No text detected on this page" : "未检测到文字内容")}
          </p>}
        </div>}
      </div>
    </div>}
  </>;
}
