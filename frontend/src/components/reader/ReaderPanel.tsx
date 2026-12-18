"use client";

import { useRef, type ReactNode } from "react";
import { ArrowLeft, BookOpen, CircleAlert, Loader2, RefreshCw, X } from "lucide-react";
import { useDialogA11y } from "@/lib/dialog-a11y";
import { useLocale, useTranslation } from "@/lib/i18n";
import styles from "./ReaderPanels.module.css";

interface PanelProps {
  name: "directory" | "info" | "options" | "bookmarks" | "shortcuts" | "thumbnails" | "overlay" | "gestures";
  title: string;
  subtitle?: string;
  icon?: ReactNode;
  count?: ReactNode;
  toolbar?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  onClose: () => void;
}

export function ReaderPanel({ name, title, subtitle, icon, count, toolbar, children, footer, onClose }: PanelProps) {
  const t = useTranslation();
  const id = `comic-${name}`;
  const drag = useRef<number | null>(null);
  const sheet = useRef<HTMLDivElement>(null);
  useDialogA11y(true, id, onClose);
  const side = name === "directory" ? "left" : name === "info" ? "right" : "center";
  const draggable = name === "options";

  return (
    <div className={styles.shade} data-side={side} onWheel={event => event.stopPropagation()}
      onClick={event => { if (event.target === event.currentTarget) onClose(); }}>
      <div ref={sheet} className={styles.panel} id={id} data-reader-panel={name} role="dialog"
        aria-modal="true" aria-labelledby={`${id}-title`} tabIndex={-1}
        onKeyDown={event => {
          // Tab and Escape belong to useDialogA11y. Never send arrows or typing to a page view.
          if (event.key === "Tab" || event.key === "Escape") return;
          event.stopPropagation();
          if (name === "shortcuts" && event.key === "?" && !event.repeat) onClose();
        }}>
        <header className={styles.header} data-drag-handle={draggable || undefined}
          onPointerDown={event => {
            if (!draggable || !event.isPrimary || (event.target as Element).closest("button")) return;
            event.currentTarget.setPointerCapture(event.pointerId);
            drag.current = event.clientY;
          }}
          onPointerMove={event => {
            if (drag.current === null || !event.isPrimary || !sheet.current) return;
            sheet.current.style.transform = `translateY(${Math.max(0, event.clientY - drag.current)}px)`;
          }}
          onPointerUp={event => {
            if (event.isPrimary && drag.current !== null && event.clientY - drag.current > 100) onClose();
          }}
          onLostPointerCapture={() => {
            drag.current = null;
            sheet.current?.style.removeProperty("transform");
          }}>
          <div className={styles.heading}>
            <div className={styles.line}>
              {icon}
              <h2 id={`${id}-title`}>{title}</h2>
              {count != null && <span className={styles.count} dir="ltr">{count}</span>}
            </div>
            {subtitle && <p title={subtitle} dir="auto">{subtitle}</p>}
          </div>
          <button type="button" data-autofocus className={styles.iconButton} aria-label={t.common.close} onClick={onClose}><X /></button>
        </header>
        {toolbar && <div className={styles.tools}>{toolbar}</div>}
        <div className={styles.body}>{children}</div>
        {footer && <footer className={styles.footer}>{footer}</footer>}
      </div>
    </div>
  );
}

export function ReaderShortcuts({ compact = false }: { compact?: boolean }) {
  const t = useTranslation();
  const en = useLocale().locale === "en";
  const rows: [string, string[]][] = [[t.reader.turnPage, ["←", "→", "A", "D"]]];
  if (!compact) rows.push([t.home.nextPage, ["↓", en ? "Space" : "空格"]], [t.home.prevPage, ["↑"]]);
  rows.push([t.reader.fullscreen, ["F"]], [t.reader.immersiveMode, ["I"]]);
  if (!compact) rows.push([t.reader.thumbnailNav, ["T"]], [t.reader.shortcuts, ["?"]]);
  rows.push([t.reader.goBack, ["Esc"]]);
  return (
    <>
      <dl className={styles.shortcuts}>
        {rows.map(([label, keys]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{keys.map(key => <kbd key={key}>{key}</kbd>)}</dd>
          </div>
        ))}
        {!compact && <div><dt>{t.reader.infoPanel}</dt><dd>{t.readerToolbar.more} → {t.readerToolbar.moreInfo}</dd></div>}
      </dl>
      {!compact && <p className={styles.hint}>{en ? "In paged modes you can also turn pages with the mouse wheel." : "单页和双页模式下，也可以用鼠标滚轮翻页。"}</p>}
    </>
  );
}

export function ReaderStatus({ title, message, loading, retry, onBack, openingUrl, filter }: {
  title: string;
  openingUrl?: string;
  filter?: string;
  message?: string;
  loading?: boolean;
  retry?: boolean;
  onBack?: () => void;
}) {
  const t = useTranslation();
  return (
    <div className={styles.status} data-reader-state={loading ? "loading" : "error"}>
      {loading && openingUrl && <img key={openingUrl} className={styles.opening} alt="" fetchPriority="high"
        style={{ filter: filter || undefined }} src={openingUrl} onLoad={e => { e.currentTarget.dataset.ready = 'true'; }} />}
      <section>
        {loading ? <Loader2 className={styles.spinner} /> : message ? <CircleAlert /> : <BookOpen />}
        <div role={loading ? "status" : "alert"}>
          <h1>{title}</h1>
          {message && <p>{message}</p>}
        </div>
        {(retry || onBack) && <div className={styles.line}>
          {onBack && <button type="button" className={retry || loading ? styles.secondary : styles.action} onClick={onBack}>
            <ArrowLeft />{t.common.back}
          </button>}
          {retry && <button type="button" className={styles.action} onClick={() => window.location.reload()}><RefreshCw />{t.reader.retry}</button>}
        </div>}
      </section>
    </div>
  );
}
