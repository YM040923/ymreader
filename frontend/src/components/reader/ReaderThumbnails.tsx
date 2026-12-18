"use client";

import { useEffect, useRef } from "react";
import { Grid2X2, ImageOff } from "lucide-react";
import { useLocale, useTranslation } from "@/lib/i18n";
import { ReaderPanel } from "./ReaderPanel";
import { panelPreviewUrl } from "./readerPanelModel";
import styles from "./ReaderPanels.module.css";

interface ThumbnailProps {
  comicId: string;
  title: string;
  pages: string[];
  current: number;
  overlay: boolean;
  onJump: (page: number) => void;
  onClose: () => void;
}

export default function ReaderThumbnails({ comicId, title, pages, current, overlay, onJump, onClose }: ThumbnailProps) {
  const t = useTranslation();
  const en = useLocale().locale === "en";
  const cloud = comicId.startsWith("c115_");
  const cloudPreview = cloud ? current : null;
  const grid = useRef<HTMLDivElement>(null);
  const selected = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    selected.current?.scrollIntoView({ block: "center", behavior: "instant" });
  }, [current]);

  useEffect(() => {
    const root = grid.current;
    if (!root) return;
    const images = root.querySelectorAll<HTMLImageElement>("img[data-preview]");
    if (!("IntersectionObserver" in window)) {
      images.forEach(img => { img.src = img.dataset.preview!; });
      return;
    }
    const observer = new IntersectionObserver(entries => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        const image = entry.target as HTMLImageElement;
        image.src = image.dataset.preview!;
        observer.unobserve(image);
      }
    });
    images.forEach(img => observer.observe(img));
    return () => observer.disconnect();
  }, [pages, comicId, cloudPreview]);

  return <ReaderPanel name={overlay ? "overlay" : "thumbnails"} icon={<Grid2X2 />} title={t.reader.thumbnailNav}
    count={`${current + 1} / ${pages.length}`} subtitle={title} onClose={onClose}>
    {cloud && <p className={styles.cloudHint}>{en ? '115 · Cached pages are previewed. Select any page to jump.' : '115 仅显示已缓存的预览，未缓存的页面也可点击跳转。'}</p>}
    <div className={styles.grid} ref={grid} data-cloud={cloud}>
      {pages.map((_, index) => {
        const active = index === current;
        const src = panelPreviewUrl(comicId, pages, index, current);
        return <button type="button" key={index} data-page={index + 1} ref={active ? selected : undefined}
          aria-label={en ? `Page ${index + 1}` : `第 ${index + 1} 页`} aria-current={active ? "page" : undefined}
          onClick={() => { onJump(index); onClose(); }}>
          {src && <span className={styles.pageImage} aria-hidden="true">
            <ImageOff />
            <img key={src} data-preview={src} loading="lazy" decoding="async" alt=""
              onError={event => { event.currentTarget.hidden = true; }} />
          </span>}
          <span className={styles.pageNumber}>{index + 1}</span>
        </button>;
      })}
    </div>
  </ReaderPanel>;
}
